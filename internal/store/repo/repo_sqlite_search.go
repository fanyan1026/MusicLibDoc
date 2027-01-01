package repo

// 关键词检索的归一化列 search_norm。
//
// SQLite 的 lower() 只折叠 ASCII：存的是 ДДТ / ÄBC，用小写关键词搜不到；而 JSON
// 回退走 Go 的 strings.ToLower（Unicode 语义）能搜到，两条路径结果不一致。归一化
// 必须在 Go 侧做，所以把结果落成一列，查询只对这一列做 LIKE。
//
// 口径里还要折全角：标签源给的 `ＴＯＫＹＯ` 与用户敲的 `TOKYO` 必须是同一个串，
// 否则搜索和歌词打分会各错一半。折叠函数与 core.PSim 共用 core.FoldWidth。

import (
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// searchNormBatch 回填旧库时每批处理的曲目数：单批太小会让 UPDATE 语句数暴涨，
// 太大则在 5 万首库上把整表读进内存。
const searchNormBatch = 2000

type searchNormRow struct {
	tkey   string
	title  string
	name   string
	album  string
	artist string
	path   string
}

const searchNormSelect = `SELECT tkey, COALESCE(title,''), COALESCE(name,''), COALESCE(album_name,''),
	COALESCE(artist,''), COALESCE(path,'') FROM tracks`

// searchNormText 是检索列的口径，必须与内存回退 matchBaseTrack 的拼接顺序、
// 大小写与全半角处理逐字一致，否则 SQLite 与 JSON 两条路径又会分叉。
func searchNormText(rec map[string]any) string {
	return searchNormTextFrom(core.Str(rec["title"]), core.Str(rec["name"]),
		core.Str(rec["album_name"]), core.Str(rec["artist"]), core.Str(rec["path"]))
}

// searchPublicNormText 与 searchNormText 同口径但不含 path，供只读访客检索，
// 防止通过命中数反推曲库绝对路径。
func searchPublicNormText(rec map[string]any) string {
	return searchPublicNormTextFrom(core.Str(rec["title"]), core.Str(rec["name"]),
		core.Str(rec["album_name"]), core.Str(rec["artist"]))
}

func searchNormTextFrom(title, name, album, artist, path string) string {
	return strings.ToLower(core.FoldWidth(title + " " + name + " " + album + " " + artist + " " + path))
}

func searchPublicNormTextFrom(title, name, album, artist string) string {
	return strings.ToLower(core.FoldWidth(title + " " + name + " " + album + " " + artist))
}

func (r *sqliteRepo) readSearchNormRows(query string, args ...interface{}) ([]searchNormRow, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var batch []searchNormRow
	for rows.Next() {
		var it searchNormRow
		if err := rows.Scan(&it.tkey, &it.title, &it.name, &it.album, &it.artist, &it.path); err != nil {
			_ = rows.Close()
			return nil, err
		}
		batch = append(batch, it)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return batch, nil
}

func (r *sqliteRepo) writeSearchNorm(batch []searchNormRow) error {
	return r.updateSearchNormBatch(batch, `UPDATE tracks SET search_norm = ?, search_public_norm = ? WHERE tkey = ?`,
		func(it searchNormRow) []interface{} {
			return []interface{}{
				searchNormTextFrom(it.title, it.name, it.album, it.artist, it.path),
				searchPublicNormTextFrom(it.title, it.name, it.album, it.artist),
				it.tkey,
			}
		})
}

// writePublicSearchNorm 只补 search_public_norm，不能把 search_norm 放进 SET 列表：
// v8 旧库的 tracks_fts_au 触发器是 AFTER UPDATE OF search_norm（无 WHEN），只要更新
// 列里出现 search_norm 就会逐行删插 FTS；此时 ensureSearchFTS 还没替换旧触发器，
// 会把「只补公开检索列」放大成全量 trigram 索引重写。
func (r *sqliteRepo) writePublicSearchNorm(batch []searchNormRow) error {
	return r.updateSearchNormBatch(batch, `UPDATE tracks SET search_public_norm = ? WHERE tkey = ?`,
		func(it searchNormRow) []interface{} {
			return []interface{}{searchPublicNormTextFrom(it.title, it.name, it.album, it.artist), it.tkey}
		})
}

func (r *sqliteRepo) updateSearchNormBatch(batch []searchNormRow, query string, args func(searchNormRow) []interface{}) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(query)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, it := range batch {
		if _, err := stmt.Exec(args(it)...); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return err
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ensureSearchNorm 补 search_norm / search_public_norm 列并回填旧库。回填是幂等的：
// 只处理 NULL 行，中途断电/取消后下次打开继续。
func (r *sqliteRepo) ensureSearchNorm() error {
	if err := r.ensureTrackColumn("search_norm", "TEXT"); err != nil {
		return err
	}
	if err := r.ensureTrackColumn("search_public_norm", "TEXT"); err != nil {
		return err
	}
	// 绝大多数启动时表里没有 NULL 行；没有这个部分索引，下面的回填探测每次
	// 都要全表扫一遍 tracks 才知道「没有要补的」。
	if _, err := r.db.Exec(`CREATE INDEX IF NOT EXISTS idx_tracks_search_norm_null ON tracks(tkey) WHERE search_norm IS NULL`); err != nil {
		return err
	}
	if _, err := r.db.Exec(`CREATE INDEX IF NOT EXISTS idx_tracks_search_public_norm_null ON tracks(tkey) WHERE search_public_norm IS NULL`); err != nil {
		return err
	}
	for {
		batch, err := r.readSearchNormRows(searchNormSelect+` WHERE search_norm IS NULL LIMIT ?`, searchNormBatch)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		if err := r.writeSearchNorm(batch); err != nil {
			return err
		}
	}
	for {
		batch, err := r.readSearchNormRows(searchNormSelect+` WHERE search_public_norm IS NULL LIMIT ?`, searchNormBatch)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		if err := r.writePublicSearchNorm(batch); err != nil {
			return err
		}
	}
}

// migrateSearchNormWidth 是 v7 迁移：口径里加了全半角折叠，v6 落库的行存的是折叠
// 前的值。按主键游标分批重算全表（不能只补 NULL——这些行不为 NULL），跑完推版本。
func (r *sqliteRepo) migrateSearchNormWidth() error {
	var ver int
	if err := r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= sqliteSchemaSearchWidth {
		return nil
	}
	last := ""
	for {
		batch, err := r.readSearchNormRows(searchNormSelect+` WHERE tkey > ? ORDER BY tkey LIMIT ?`, last, searchNormBatch)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		last = batch[len(batch)-1].tkey
		if err := r.writeSearchNorm(batch); err != nil {
			return err
		}
	}
	if _, err := r.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, sqliteSchemaSearchWidth)); err != nil {
		return err
	}
	logf("INFO", "search_norm 已按全半角折叠口径重算")
	return nil
}

// ensureSchemaVersion 把 user_version 提到当前版本。版本号只在这一处写，
// 避免每加一列就多一个“顺手提版本”的地方，两个写入方迟早互相把版本压回去。
func (r *sqliteRepo) ensureSchemaVersion() error {
	var ver int
	if err := r.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= sqliteSchemaVersion {
		return nil
	}
	if _, err := r.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, sqliteSchemaVersion)); err != nil {
		return err
	}
	logf("INFO", fmt.Sprintf("SQLite schema upgraded to v%d", sqliteSchemaVersion))
	return nil
}
