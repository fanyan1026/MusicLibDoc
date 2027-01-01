package repo

// SQLite v2 规范化结构：tracks 的核心查询字段拆成独立列并建索引，
// 其余不稳定字段放在 extra_json；albums / album_meta 仍以 JSON 明细保存。
// 旧版 docs(kind,id,json) 表保留作只读迁移来源，不再参与新写入。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// sqliteSchemaVersion 9：FTS 更新触发器只在 search_norm 真变化时维护索引，
// 避免改标记/歌词/无损结论也重写 trigram。v8 是关键词 FTS5 trigram 索引，
// v7 是 search_norm 全半角折叠，v6 是 search_norm 列本身，
// v5 是目录/排序索引，v4 是扫描断点表。
const sqliteSchemaVersion = 9
const sqliteSchemaLossless = 3
const sqliteSchemaCheckpoint = 4
const sqliteSchemaSearchWidth = 7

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
  search_norm TEXT,
  search_public_norm TEXT,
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
	{"search_norm", trackColText},
	{"search_public_norm", trackColText},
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
func upsertRepoRecord(tx *sql.Tx, kind, id string, rec map[string]any) error {
	switch kind {
	case "tracks":
		// 曲目行由 encodeTrackRow 只序列化 extra_json；这里不能再先对整个
		// rec 做一次无用的 json.Marshal，十万级批量落库能省一倍序列化。
		args, err := encodeTrackRow(id, rec)
		if err != nil {
			return err
		}
		_, err = tx.Exec(sqlUpsertTrack, args...)
		return err
	case "albums", "album_meta":
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if kind == "albums" {
			_, err = tx.Exec(sqlUpsertAlbum, id, string(b))
		} else {
			_, err = tx.Exec(sqlUpsertAlbumMeta, id, string(b))
		}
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
	rec  map[string]any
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
		logf("INFO", fmt.Sprintf("SQLite schema upgraded to v2 (%d legacy docs migrated)", len(rowsData)))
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
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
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
	if err := r.ensureSearchNorm(); err != nil {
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
	if err := r.ensureCheckpointSchema(); err != nil {
		return err
	}
	if err := r.migrateSearchNormWidth(); err != nil {
		return err
	}
	if err := r.ensureQueryIndexes(); err != nil {
		return err
	}
	return r.ensureSchemaVersion()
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
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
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
			rec := map[string]any{}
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
		logf("INFO", fmt.Sprintf("SQLite schema upgraded to v%d (%d tracks backfilled)", sqliteSchemaLossless, len(items)))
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
		var rec map[string]any
		if err := json.Unmarshal([]byte(js), &rec); err != nil {
			return nil, fmt.Errorf("旧库记录解析失败(%s/%s): %w", kind, id, err)
		}
		out = append(out, legacyDocRow{kind: kind, id: id, rec: rec})
	}
	return out, rows.Err()
}

// writeAllRows 在已清空四张表的事务里写入全部曲目、专辑、专辑元数据与 meta。
func writeAllRows(tx *sql.Tx, lib *model.Library) error {
	for _, id := range lib.TrackKeys() {
		t := lib.Tracks[id]
		if err := upsertRepoRecord(tx, "tracks", id, codec.Obj(t)); err != nil {
			return err
		}
	}
	for id, rec := range lib.Albums {
		if err := upsertRepoRecord(tx, "albums", id, codec.Obj(rec)); err != nil {
			return err
		}
	}
	for id, rec := range lib.AlbumMeta {
		if err := upsertRepoRecord(tx, "album_meta", id, codec.Obj(rec)); err != nil {
			return err
		}
	}
	for k, v := range libraryMeta(lib) {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		if _, err := tx.Exec(sqlUpsertMeta, k, string(b)); err != nil {
			return err
		}
	}
	return nil
}

func (r *sqliteRepo) loadTrackRows() (map[string]model.Track, error) {
	tbl := make(map[string]model.Track)
	rows, err := r.db.Query(sqlSelectTrack)
	if err != nil {
		return nil, sqliteReadError(err)
	}
	defer rows.Close()
	for rows.Next() {
		tkey, rec, sErr := scanTrackRow(rows)
		if sErr != nil {
			// 单行扩展 JSON 损坏只跳过这一行并留日志，不能把整库判成损坏：
			// 否则一条记录就会让整个曲库进入写保护/被改名留档。
			logf("WARN", fmt.Sprintf("跳过损坏的曲目记录(%s): %v", tkey, sErr))
			r.loadSkipped++
			continue
		}
		tbl[tkey] = codec.TrackFromObj(rec)
	}
	if err := rows.Err(); err != nil {
		return nil, sqliteReadError(err)
	}
	return tbl, nil
}

func (r *sqliteRepo) loadJSONTable(table, query string) (map[string]model.Album, error) {
	tbl := make(map[string]model.Album)
	rows, err := r.db.Query(query)
	if err != nil {
		return nil, sqliteReadError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, js string
		if err := rows.Scan(&k, &js); err != nil {
			return nil, sqliteReadError(err)
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(js), &rec); err != nil {
			logf("WARN", fmt.Sprintf("跳过损坏的 %s 记录(%s): %v", table, k, err))
			r.loadSkipped++
			continue
		}
		tbl[k] = codec.AlbumFromObj(rec)
	}
	if err := rows.Err(); err != nil {
		return nil, sqliteReadError(err)
	}
	return tbl, nil
}
