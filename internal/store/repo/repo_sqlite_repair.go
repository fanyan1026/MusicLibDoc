package repo

// SQLite 曲库坏行修复：--repair-db 使用。先备份原库，再在同一个写事务里
// 删除 JSON 无法解析的 tracks/albums/album_meta/meta 行，保留其余正常数据，
// 解除「loadSkipped > 0 后拒绝全量重写」的死锁状态。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// RepairSQLite 按曲库 JSON 路径推导同目录的 SQLite 库，执行备份与坏行清理，
// 返回备份路径与删除行数。对外门面 store.RepairLibraryDB 负责传入当前 dbPath。
func RepairSQLite(jsonPath string) (string, int, error) {
	return repairSQLiteBadRows(sqlitePathOf(jsonPath))
}

// repairSQLiteBadRows 对指定数据库文件执行备份 + 清理坏行；data/tracks.sqlite 固定路径
// 由 RepairSQLite 传入，单测可直接指向临时库。
func repairSQLiteBadRows(path string) (string, int, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0, errors.New("曲库数据库不存在（data/tracks.sqlite），无需修复")
		}
		return "", 0, fmt.Errorf("无法访问曲库数据库：%w", err)
	}
	ctx := context.Background()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return "", 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=1000"); err != nil {
		return "", 0, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	if err := sqliteCheckpointTruncate(ctx, conn); err != nil {
		return "", 0, err
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return "", 0, fmt.Errorf("无法锁定曲库数据库（请先停止乐库医生服务再重试）：%w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()
	backup, err := backupSQLiteFile(path)
	if err != nil {
		return "", 0, fmt.Errorf("备份曲库数据库失败，未做任何修改：%w", err)
	}
	removed, err := deleteInvalidSQLiteRows(ctx, conn)
	if err != nil {
		return backup, 0, fmt.Errorf("修复曲库数据库失败，事务已回滚（原库备份在 %s）：%w", backup, err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return backup, 0, fmt.Errorf("提交曲库修复失败，事务已回滚（原库备份在 %s）：%w", backup, err)
	}
	committed = true
	return backup, removed, nil
}

// sqliteCheckpointTruncate 在备份前把 WAL 合并回主库并截断；有其他连接占用时
// 直接拒绝，避免备份到一半的数据库文件。
func sqliteCheckpointTruncate(ctx context.Context, conn *sql.Conn) error {
	var busy, logFrames, checkpointed int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("检查曲库 WAL 状态失败：%w", err)
	}
	if busy != 0 {
		return errors.New("曲库数据库正被其他进程使用，请先停止乐库医生服务后再运行 --repair-db")
	}
	return nil
}

// backupSQLiteFile 复制主库文件为唯一备份名并 fsync；返回备份路径。
func backupSQLiteFile(path string) (string, error) {
	base := path + ".bak-" + time.Now().Format("20060102-150405")
	backup := base
	for i := 1; ; i++ {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			break
		}
		backup = fmt.Sprintf("%s-%d", base, i)
	}
	src, err := os.Open(path) // #nosec G304 -- 固定数据目录曲库数据库
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- 备份路径由数据目录派生
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(backup)
		return "", err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		_ = os.Remove(backup)
		return "", err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(backup)
		return "", err
	}
	return backup, nil
}

// deleteInvalidSQLiteRows 在同一事务内清理四张表的损坏 JSON 行并返回删除总数。
func deleteInvalidSQLiteRows(ctx context.Context, conn *sql.Conn) (int, error) {
	total := 0
	for _, spec := range []struct {
		table, query string
		bad          func(sql.NullString) bool
	}{
		{"tracks", `SELECT rowid, CAST(tkey AS TEXT), CAST(extra_json AS TEXT) FROM tracks`, badTrackExtraJSON},
		{"albums", `SELECT rowid, CAST(k AS TEXT), CAST(json AS TEXT) FROM albums`, badJSONObject},
		{"album_meta", `SELECT rowid, CAST(k AS TEXT), CAST(json AS TEXT) FROM album_meta`, badJSONObject},
		{"meta", `SELECT rowid, CAST(k AS TEXT), CAST(v AS TEXT) FROM meta`, badJSONValue},
	} {
		n, err := purgeBadRows(ctx, conn, spec.table, spec.query, spec.bad)
		if err != nil {
			return total, fmt.Errorf("%s: %w", spec.table, err)
		}
		total += n
	}
	return total, nil
}

func purgeBadRows(ctx context.Context, conn *sql.Conn, table, query string, bad func(sql.NullString) bool) (int, error) {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return 0, err
	}
	var rowIDs []int64
	for rows.Next() {
		var rowID int64
		var key sql.NullString
		var raw sql.NullString
		if err := rows.Scan(&rowID, &key, &raw); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if !key.Valid || bad(raw) {
			rowIDs = append(rowIDs, rowID)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	deleted := 0
	for _, rowID := range rowIDs {
		// 表名只来自本函数固定表清单（普通 rowid 表，可清理 NULL 主键坏行），值走占位符。
		if _, err := conn.ExecContext(ctx, "DELETE FROM "+table+" WHERE rowid=?", rowID); err != nil { // #nosec G202 -- 表名只来自本函数固定表清单，值全部走占位符
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

func badTrackExtraJSON(raw sql.NullString) bool {
	if !raw.Valid {
		return true
	}
	s := strings.TrimSpace(raw.String)
	if s == "" || s == "{}" {
		return false
	}
	var rec map[string]any
	return json.Unmarshal([]byte(s), &rec) != nil || rec == nil
}

func badJSONObject(raw sql.NullString) bool {
	if !raw.Valid {
		return true
	}
	var rec map[string]any
	return json.Unmarshal([]byte(raw.String), &rec) != nil || rec == nil
}

func badJSONValue(raw sql.NullString) bool {
	if !raw.Valid {
		return true
	}
	var v any
	return json.Unmarshal([]byte(raw.String), &v) != nil
}
