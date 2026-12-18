package store

// SQLite v2 规范化结构：tracks 的核心查询字段拆成独立列并建索引，
// 其余不稳定字段放在 extra_json；albums / album_meta 仍以 JSON 明细保存。
// 旧版 docs(kind,id,json) 表保留作只读迁移来源，不再参与新写入。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const sqliteSchemaVersion = 4
const sqliteSchemaLossless = 3
const sqliteSchemaCheckpoint = 4

const sqlSchemaV2 = `
CREATE TABLE IF NOT EXISTS tracks(
  tkey TEXT PRIMARY KEY,
  id TEXT,
  path TEXT,
  name TEXT,
  title TEXT,
  artist TEXT,
  artist_id TEXT,
  album TEXT,
  album_id TEXT,
  album_name TEXT,
  album_artist TEXT,
  album_dir TEXT,
  track_no TEXT,
  disc TEXT,
  year REAL,
  duration REAL,
  lrc_path TEXT,
  lrc_name TEXT,
  cover_hash TEXT,
  cover_embedded_path TEXT,
  sig TEXT,
  mtime REAL,
  status TEXT,
  lossless_level TEXT,
  extra_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_tracks_album_id ON tracks(album_id);
CREATE INDEX IF NOT EXISTS idx_tracks_album_artist ON tracks(album_artist);
CREATE INDEX IF NOT EXISTS idx_tracks_artist ON tracks(artist);
CREATE INDEX IF NOT EXISTS idx_tracks_artist_id ON tracks(artist_id);
CREATE INDEX IF NOT EXISTS idx_tracks_path ON tracks(path);
CREATE INDEX IF NOT EXISTS idx_tracks_lrc_path ON tracks(lrc_path);
CREATE INDEX IF NOT EXISTS idx_tracks_title ON tracks(title);
CREATE INDEX IF NOT EXISTS idx_tracks_mtime ON tracks(mtime);
CREATE TABLE IF NOT EXISTS albums(
  k TEXT PRIMARY KEY,
  json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS album_meta(
  k TEXT PRIMARY KEY,
  json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS meta(
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS scan_checkpoint(
  id INTEGER PRIMARY KEY CHECK(id=1),
  fingerprint TEXT NOT NULL,
  total INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS scan_checkpoint_tracks(
  path TEXT PRIMARY KEY,
  rec_json TEXT NOT NULL,
  alias_from TEXT NOT NULL DEFAULT ''
);`

type trackColKind int

const (
	trackColText trackColKind = iota
	trackColNumber
)

type trackColumn struct {
	name string
	kind trackColKind
}

// trackColumns 顺序同时用于建 INSERT/SELECT 与扫描参数，首列 tkey 是旧库 map 键。
var trackColumns = []trackColumn{
	{"tkey", trackColText},
	{"id", trackColText},
	{"path", trackColText},
	{"name", trackColText},
	{"title", trackColText},
	{"artist", trackColText},
	{"artist_id", trackColText},
	{"album", trackColText},
	{"album_id", trackColText},
	{"album_name", trackColText},
	{"album_artist", trackColText},
	{"album_dir", trackColText},
	{"track_no", trackColText},
	{"disc", trackColText},
	{"year", trackColNumber},
	{"duration", trackColNumber},
	{"lrc_path", trackColText},
	{"lrc_name", trackColText},
	{"cover_hash", trackColText},
	{"cover_embedded_path", trackColText},
	{"sig", trackColText},
	{"mtime", trackColNumber},
	{"status", trackColText},
	{"lossless_level", trackColText},
	{"extra_json", trackColText},
}

var sqlUpsertTrack = buildUpsertSQL("tracks", trackColumns)
var sqlSelectTrack = buildSelectSQL("tracks", trackColumns)

func buildUpsertSQL(table string, cols []trackColumn) string {
	names := make([]string, len(cols))
	marks := make([]string, len(cols))
	sets := make([]string, 0, len(cols)-1)
	for i, c := range cols {
		names[i] = c.name
		marks[i] = "?"
		if i > 0 {
			sets = append(sets, c.name+"=excluded."+c.name)
		}
	}
	return fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(tkey) DO UPDATE SET %s",
		table, strings.Join(names, ","), strings.Join(marks, ","), strings.Join(sets, ","))
}

func buildSelectSQL(table string, cols []trackColumn) string {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.name
	}
	return fmt.Sprintf("SELECT %s FROM %s", strings.Join(names, ","), table)
}

// encodeTrackRow 把一条曲目记录拆成规范化列参数；未能直接入列的字段统一留在 extra_json。
func encodeTrackRow(tkey string, rec core.Obj) ([]interface{}, error) {
	extra := make(core.Obj, len(rec))
	for k, v := range rec {
		extra[k] = v
	}
	args := make([]interface{}, len(trackColumns))
	for i, col := range trackColumns {
		if col.name == "tkey" {
			args[i] = tkey
			continue
		}
		if col.name == "extra_json" {
			continue
		}
		if col.name == "lossless_level" {
			args[i] = losslessLevel(rec)
			continue
		}
		v, ok := extra[col.name]
		if !ok {
			continue
		}
		if f, stored := encodeTrackCol(col, v); stored {
			args[i] = f
			delete(extra, col.name)
		}
	}
	b, err := json.Marshal(extra)
	if err != nil {
		return nil, err
	}
	args[len(trackColumns)-1] = string(b)
	return args, nil
}

func encodeTrackCol(col trackColumn, v interface{}) (interface{}, bool) {
	if col.kind == trackColText {
		s, ok := v.(string)
		return s, ok
	}
	f, ok := jsonNumber(v)
	return f, ok
}

func jsonNumber(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func trackRowPointers(vals []interface{}) []interface{} {
	ptrs := make([]interface{}, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	return ptrs
}

// scanTrackRow 读取一行规范化曲目并还原成与旧 JSON 加载一致的 core.Obj。
func scanTrackRow(rows *sql.Rows) (string, core.Obj, error) {
	vals := make([]interface{}, len(trackColumns))
	if err := rows.Scan(trackRowPointers(vals)...); err != nil {
		return "", nil, err
	}
	rec := core.Obj{}
	if raw, ok := vals[len(vals)-1].(string); ok && raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return "", nil, err
		}
	}
	tkey := ""
	for i, col := range trackColumns {
		if col.name == "tkey" {
			tkey, _ = vals[i].(string)
			continue
		}
		if vals[i] == nil || col.name == "extra_json" || col.name == "lossless_level" {
			continue
		}
		if col.kind == trackColText {
			if s, ok := vals[i].(string); ok {
				rec[col.name] = s
			}
			continue
		}
		if f, ok := decodeDBFloat(vals[i]); ok {
			rec[col.name] = f
		}
	}
	return tkey, rec, nil
}

func decodeDBFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case []byte:
		var f float64
		_, err := fmt.Sscan(string(x), &f)
		return f, err == nil
	}
	return 0, false
}

// losslessLevel 从曲目记录提取无损检测结论，写入独立列供 SQL 筛选；
// 列只是投影，不改变 extra_json 里的原始 lossless/issues 字段。
func losslessLevel(rec core.Obj) string {
	if lm, ok := rec["lossless"].(core.Obj); ok {
		if lv := strings.ToLower(strings.TrimSpace(core.Str(lm["level"]))); lv != "" {
			return lv
		}
	}
	if issues, ok := rec["issues"].([]interface{}); ok {
		for _, item := range issues {
			if m, ok := item.(core.Obj); ok && core.Str(m["code"]) == "fake_lossless" {
				return "fake"
			}
		}
	}
	if issues, ok := rec["issues"].([]core.Obj); ok {
		for _, m := range issues {
			if core.Str(m["code"]) == "fake_lossless" {
				return "fake"
			}
		}
	}
	return ""
}

func upsertRepoRecord(tx *sql.Tx, kind, id string, rec core.Obj) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	switch kind {
	case "tracks":
		args, err := encodeTrackRow(id, rec)
		if err != nil {
			return err
		}
		_, err = tx.Exec(sqlUpsertTrack, args...)
		return err
	case "albums":
		_, err = tx.Exec(sqlUpsertAlbum, id, string(b))
		return err
	case "album_meta":
		_, err = tx.Exec(sqlUpsertAlbumMeta, id, string(b))
		return err
	}
	return nil
}

const (
	sqlUpsertAlbum     = `INSERT INTO albums(k,json) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET json=excluded.json`
	sqlDelAlbum        = `DELETE FROM albums WHERE k=?`
	sqlUpsertAlbumMeta = `INSERT INTO album_meta(k,json) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET json=excluded.json`
	sqlDelAlbumMeta    = `DELETE FROM album_meta WHERE k=?`
)

func deleteRepoRecord(tx *sql.Tx, kind, id string) error {
	switch kind {
	case "tracks":
		_, err := tx.Exec(`DELETE FROM tracks WHERE tkey=?`, id)
		return err
	case "albums":
		_, err := tx.Exec(sqlDelAlbum, id)
		return err
	case "album_meta":
		_, err := tx.Exec(sqlDelAlbumMeta, id)
		return err
	}
	return nil
}

type legacyDocRow struct {
	kind string
	id   string
	rec  core.Obj
}

// migrateLegacyDocs 把旧 docs 表行迁入新表并写入 user_version；整个过程在一个事务内。
func (r *sqliteRepo) migrateLegacyDocs() error {
	var ver int
	if err := r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= 2 {
		return nil
	}
	rowsData, err := readLegacyDocs(r.db)
	if err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, doc := range rowsData {
		if err := upsertRepoRecord(tx, doc.kind, doc.id, doc.rec); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`PRAGMA user_version = 2`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(rowsData) > 0 {
		Logf("INFO", fmt.Sprintf("SQLite schema upgraded to v2 (%d legacy docs migrated)", len(rowsData)))
	}
	return nil
}

// ensureTrackColumn 兼容缺少新列的旧库：SQLite 不支持 ADD COLUMN IF NOT EXISTS。
func (r *sqliteRepo) ensureTrackColumn(name, ddl string) error {
	rows, err := r.db.Query(`PRAGMA table_info(tracks)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var colName, colType string
		var dflt interface{}
		if err := rows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		if colName == name {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = r.db.Exec(`ALTER TABLE tracks ADD COLUMN ` + name + ` ` + ddl)
	return err
}

// ensureSchema 建表、补齐 v3 派生列并执行迁移。
func (r *sqliteRepo) ensureSchema() error {
	if _, err := r.db.Exec(sqlSchemaV2); err != nil {
		return err
	}
	if err := r.ensureTrackColumn("lossless_level", "TEXT"); err != nil {
		return err
	}
	if _, err := r.db.Exec(`CREATE INDEX IF NOT EXISTS idx_tracks_lossless ON tracks(lossless_level)`); err != nil {
		return err
	}
	if err := r.migrateLegacyDocs(); err != nil {
		return err
	}
	if err := r.migrateLosslessColumn(); err != nil {
		return err
	}
	return r.ensureCheckpointSchema()
}

// ensureCheckpointSchema 创建扫描断点表并把 schema 标记到 v4。
func (r *sqliteRepo) ensureCheckpointSchema() error {
	var ver int
	if err := r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= sqliteSchemaCheckpoint {
		return nil
	}
	if _, err := r.db.Exec(sqlSchemaV2); err != nil {
		return err
	}
	if _, err := r.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, sqliteSchemaCheckpoint)); err != nil {
		return err
	}
	return nil
}

// migrateLosslessColumn 为 v2 库回填 lossless_level 派生列并标记 v3。
func (r *sqliteRepo) migrateLosslessColumn() error {
	var ver int
	if err := r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= sqliteSchemaLossless {
		return nil
	}
	type row struct {
		key string
		lv  string
		js  string
	}
	rows, err := r.db.Query(`SELECT tkey, COALESCE(lossless_level,''), extra_json FROM tracks`)
	if err != nil {
		return err
	}
	var items []row
	for rows.Next() {
		var it row
		if err := rows.Scan(&it.key, &it.lv, &it.js); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, it := range items {
		lv := it.lv
		if lv == "" {
			rec := core.Obj{}
			if strings.TrimSpace(it.js) != "" && it.js != "{}" {
				if uerr := json.Unmarshal([]byte(it.js), &rec); uerr != nil {
					return fmt.Errorf("曲目 %s 额外字段解析失败: %w", it.key, uerr)
				}
			}
			lv = losslessLevel(rec)
		}
		if _, err := tx.Exec(`UPDATE tracks SET lossless_level=? WHERE tkey=?`, lv, it.key); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := r.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, sqliteSchemaLossless)); err != nil {
		return err
	}
	if len(items) > 0 || ver > 0 {
		Logf("INFO", fmt.Sprintf("SQLite schema upgraded to v%d (%d tracks backfilled)", sqliteSchemaLossless, len(items)))
	}
	return nil
}

func readLegacyDocs(db *sql.DB) ([]legacyDocRow, error) {
	var exists int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='docs'`).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, nil
	}
	rows, err := db.Query(`SELECT kind,id,json FROM docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []legacyDocRow
	for rows.Next() {
		var kind, id, js string
		if err := rows.Scan(&kind, &id, &js); err != nil {
			return nil, err
		}
		if !isTableKey(kind) {
			continue
		}
		var rec core.Obj
		if err := json.Unmarshal([]byte(js), &rec); err != nil {
			return nil, fmt.Errorf("旧库记录解析失败(%s/%s): %w", kind, id, err)
		}
		out = append(out, legacyDocRow{kind: kind, id: id, rec: rec})
	}
	return out, rows.Err()
}

func (r *sqliteRepo) loadTrackRows() (core.Obj, error) {
	tbl := core.Obj{}
	rows, err := r.db.Query(sqlSelectTrack)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	defer rows.Close()
	for rows.Next() {
		tkey, rec, sErr := scanTrackRow(rows)
		if sErr != nil {
			return nil, fmt.Errorf("%w: 曲目记录解析失败(%s): %v", ErrRepoCorrupt, tkey, sErr)
		}
		tbl[tkey] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	return tbl, nil
}

func (r *sqliteRepo) loadJSONTable(table, query string) (core.Obj, error) {
	tbl := core.Obj{}
	rows, err := r.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, js string
		if err := rows.Scan(&k, &js); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
		}
		var rec core.Obj
		if err := json.Unmarshal([]byte(js), &rec); err != nil {
			return nil, fmt.Errorf("%w: %s 记录解析失败(%s): %v", ErrRepoCorrupt, table, k, err)
		}
		tbl[k] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	return tbl, nil
}
