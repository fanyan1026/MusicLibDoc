package repo

// 扫描断点：把已解析完成的曲目记录分批写入 SQLite，扫描被取消或异常中断后
// 下次同条件扫描可以跳过已完成文件。断点只保存「扫描结果」，不改动正式曲库；
// 正式提交成功后由任务层调用 ClearScanCheckpoint 清空。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// ScanCheckpointTrack 是断点表中的一条已完成曲目。
type ScanCheckpointTrack struct {
	Path      string
	Rec       model.Track
	AliasFrom string
}

// withCheckpointDB 在 SQLite 模式下短暂独占存储连接执行断点读写；
// JSON 回退模式不提供断点（直接返回 nil，扫描照常从头开始）。
func withCheckpointDB(fn func(sr *sqliteRepo) error) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	repo := activeRepo()
	sr, ok := repo.(*sqliteRepo)
	if !ok {
		return nil
	}
	sr.opMu.Lock()
	defer sr.opMu.Unlock()
	if err := sr.openLocked(); err != nil {
		return err
	}
	defer sr.closeAfterOpLocked()
	return fn(sr)
}

// BeginScanCheckpoint 开始或恢复一次扫描断点：指纹相同则返回已完成曲目，
// 否则清空旧断点并建立新记录。
func BeginScanCheckpoint(fingerprint string, total int) ([]ScanCheckpointTrack, error) {
	var out []ScanCheckpointTrack
	err := withCheckpointDB(func(sr *sqliteRepo) error {
		var fp string
		qerr := sr.db.QueryRow(`SELECT fingerprint FROM scan_checkpoint WHERE id=1`).Scan(&fp)
		if qerr == sql.ErrNoRows || (qerr == nil && fp != fingerprint) {
			return resetScanCheckpoint(sr, fingerprint, total)
		}
		if qerr != nil {
			return qerr
		}
		if _, err := sr.db.Exec(`UPDATE scan_checkpoint SET total=?, updated_at=? WHERE id=1`, total, time.Now().Unix()); err != nil {
			return err
		}
		rows, err := sr.db.Query(`SELECT path,rec_json,alias_from FROM scan_checkpoint_tracks`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p, js, alias string
			if err := rows.Scan(&p, &js, &alias); err != nil {
				return err
			}
			rec := map[string]any{}
			if js != "" && js != "{}" {
				if err := json.Unmarshal([]byte(js), &rec); err != nil {
					continue // 单条断点记录损坏时跳过，重新扫描该文件
				}
			}
			out = append(out, ScanCheckpointTrack{Path: p, Rec: codec.TrackFromObj(rec), AliasFrom: alias})
		}
		return rows.Err()
	})
	return out, err
}

func resetScanCheckpoint(sr *sqliteRepo, fingerprint string, total int) error {
	tx, err := sr.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM scan_checkpoint_tracks`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM scan_checkpoint`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO scan_checkpoint(id,fingerprint,total,done,updated_at) VALUES(1,?,?,0,?)`,
		fingerprint, total, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// AppendScanCheckpointTracks 批量写入已完成的曲目记录；指纹不一致（旧任务
// 延迟写入）时直接忽略，避免污染新扫描的断点。
func AppendScanCheckpointTracks(fingerprint string, items []ScanCheckpointTrack) error {
	if len(items) == 0 {
		return nil
	}
	return withCheckpointDB(func(sr *sqliteRepo) error {
		var fp string
		if err := sr.db.QueryRow(`SELECT fingerprint FROM scan_checkpoint WHERE id=1`).Scan(&fp); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		if fp != fingerprint {
			return nil
		}
		return appendCheckpointTx(sr, items)
	})
}

func appendCheckpointTx(sr *sqliteRepo, items []ScanCheckpointTrack) error {
	tx, err := sr.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`INSERT INTO scan_checkpoint_tracks(path,rec_json,alias_from) VALUES(?,?,?)
		ON CONFLICT(path) DO UPDATE SET rec_json=excluded.rec_json, alias_from=excluded.alias_from`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		b, merr := json.Marshal(codec.Obj(it.Rec))
		if merr != nil {
			return fmt.Errorf("断点曲目编码失败(%s): %w", it.Path, merr)
		}
		if _, err := stmt.Exec(it.Path, string(b), it.AliasFrom); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE scan_checkpoint SET done=(SELECT COUNT(*) FROM scan_checkpoint_tracks), updated_at=? WHERE id=1`, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearScanCheckpoint 删除当前扫描断点；通常在曲库提交成功后调用。
func ClearScanCheckpoint() error {
	return withCheckpointDB(func(sr *sqliteRepo) error {
		tx, err := sr.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Exec(`DELETE FROM scan_checkpoint_tracks`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM scan_checkpoint`); err != nil {
			return err
		}
		return tx.Commit()
	})
}
