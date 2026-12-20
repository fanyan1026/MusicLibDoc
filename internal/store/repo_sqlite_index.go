package store

// 曲库列表的查询索引：生成列 + 两条索引的建表侧逻辑。表达式口径在
// repo_sqlite_query.go（albumDirNormSQL / trackOrderSQL），这里只负责把结构补齐。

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
	return nil
}
