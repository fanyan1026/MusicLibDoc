package repo

// 曲库列表的查询索引：生成列 + 两条索引的建表侧逻辑。表达式口径在
// repo_sqlite_query.go（albumDirNormSQL / trackOrderSQL），这里只负责把结构补齐。

import (
	"database/sql"
	"strings"
)

// ensureTrackGeneratedColumn 补一个生成列。不能复用 ensureTrackColumn：
// PRAGMA table_info 不列生成列（只有 table_xinfo 列），拿 table_info 判存在性会
// 每次打开都去 ALTER，直接撞 duplicate column name 打不开库。
func (r *sqliteRepo) ensureTrackGeneratedColumn(name, ddl string) error {
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_xinfo('tracks') WHERE name = ?`, name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := r.db.Exec(`ALTER TABLE tracks ADD COLUMN ` + name + ` ` + ddl)
	return err
}

// ensureQueryIndexes 给曲库列表补两条索引（版本号由 ensureSchemaVersion 统一写）：
//   - album_dir_norm：album_dir 归一化后的生成列（写入方不用管，派生值由 SQLite 算），
//     目录过滤走它上面的索引，不再每次点目录全表扫表达式；
//   - idx_tracks_order：与 trackOrderSQL 同构，深页翻页不再整库排序。
//
// 生成列是 VIRTUAL，索引在首次创建时把值算进索引，旧库不需要单独回填。
func (r *sqliteRepo) ensureQueryIndexes() error {
	if err := r.ensureTrackGeneratedColumn("album_dir_norm",
		`TEXT GENERATED ALWAYS AS (`+albumDirNormSQL+`) VIRTUAL`); err != nil {
		return err
	}
	for _, ddl := range []string{trackDirIndexSQL, trackOrderIndexSQL} {
		if _, err := r.db.Exec(ddl); err != nil {
			return err
		}
	}
	return r.ensureSearchFTS()
}

// ensureSearchFTS 维护关键词检索的 FTS5 trigram 索引与同步触发器。
// 只给 >=3 个字符的关键词加速（trigram 的最小匹配长度），1~2 字仍走 LIKE；
// 万级库不需要它，但十万级里稀有关键词可从全表扫描降到毫秒级。
// 极端环境没有 FTS5/trigram 时记录 WARN 并回退 LIKE，不阻止应用启动。
func (r *sqliteRepo) ensureSearchFTS() error {
	ver, hasTable, triggers, auCurrent, err := r.searchFTSState()
	if err != nil {
		return err
	}
	if ver >= sqliteSchemaVersion && hasTable && triggers == 3 && auCurrent {
		return nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// 旧库没有 FTS 表时先建表；已有表（v8→v9 只换触发器、或 user_version 被
	// 提前写成 9 但 AU 仍是旧定义）不重建表，避免十万首升级时白跑一次 rebuild。
	// AI/AD 用幂等 IF NOT EXISTS，AU 主动替换成带 WHEN 的新定义。所有 DDL 放
	// 同一事务，失败整体回滚并回退 LIKE。
	if !hasTable {
		if err := createSearchFTSTable(tx); err != nil {
			logf("WARN", "SQLite FTS5 检索索引不可用，已回退 LIKE 扫描: "+err.Error())
			return nil
		}
	}
	if err := ensureSearchFTSObjects(tx, !hasTable || triggers < 3); err != nil {
		logf("WARN", "SQLite FTS5 检索索引不可用，已回退 LIKE 扫描: "+err.Error())
		return nil
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.ftsState.Store(0)
	return nil
}

func (r *sqliteRepo) searchFTSState() (ver int, hasTable bool, triggers int, auCurrent bool, err error) {
	if err = r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return
	}
	hasTable, triggers, auCurrent, err = querySearchFTSState(r.db)
	return
}

// querySearchFTSState 读取 FTS 表与三个同步触发器的现状；AU 触发器必须是
// 只在 search_norm 真变化时才维护索引的 v9 定义，旧定义会导致更新非检索字段
// 也重写 trigram。
func querySearchFTSState(db *sql.DB) (hasTable bool, triggers int, auCurrent bool, err error) {
	var n int
	if err = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE type='table' AND name='tracks_fts'`).Scan(&n); err != nil {
		return
	}
	hasTable = n == 1
	rows, qerr := db.Query(`SELECT name, COALESCE(sql,'') FROM sqlite_master
		WHERE type='trigger' AND name IN ('tracks_fts_ai','tracks_fts_ad','tracks_fts_au')`)
	if qerr != nil {
		err = qerr
		return
	}
	defer rows.Close()
	for rows.Next() {
		var name, sqlText string
		if serr := rows.Scan(&name, &sqlText); serr != nil {
			err = serr
			return
		}
		triggers++
		if name == "tracks_fts_au" {
			auCurrent = ftsUpdateTriggerCurrent(sqlText)
		}
	}
	err = rows.Err()
	return
}

func ftsUpdateTriggerCurrent(sqlText string) bool {
	norm := strings.ToLower(strings.Join(strings.Fields(sqlText), " "))
	return strings.Contains(norm, "when old.search_norm is not new.search_norm")
}

func createSearchFTSTable(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS tracks_fts USING fts5(
		search_norm,
		content='tracks',
		content_rowid='rowid',
		tokenize='trigram'
	)`)
	return err
}

func ensureSearchFTSObjects(tx *sql.Tx, rebuild bool) error {
	ddls := []string{
		`CREATE TRIGGER IF NOT EXISTS tracks_fts_ai AFTER INSERT ON tracks BEGIN
			INSERT INTO tracks_fts(rowid, search_norm) VALUES (new.rowid, new.search_norm);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tracks_fts_ad AFTER DELETE ON tracks BEGIN
			INSERT INTO tracks_fts(tracks_fts, rowid, search_norm) VALUES('delete', old.rowid, old.search_norm);
		END`,
		`DROP TRIGGER IF EXISTS tracks_fts_au`,
		`CREATE TRIGGER tracks_fts_au AFTER UPDATE OF search_norm ON tracks
		WHEN old.search_norm IS NOT new.search_norm
		BEGIN
			INSERT INTO tracks_fts(tracks_fts, rowid, search_norm) VALUES('delete', old.rowid, old.search_norm);
			INSERT INTO tracks_fts(rowid, search_norm) VALUES (new.rowid, new.search_norm);
		END`,
	}
	for _, ddl := range ddls {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}
	if rebuild {
		_, err := tx.Exec(`INSERT INTO tracks_fts(tracks_fts) VALUES('rebuild')`)
		return err
	}
	return nil
}
