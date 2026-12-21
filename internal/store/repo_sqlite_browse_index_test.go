package store

// 曲库列表两条索引的守卫：目录过滤必须走 album_dir_norm，翻页必须走 idx_tracks_order。
//
// 这两条索引都不是「加了就万事大吉」：SQLite 只有表达式逐字对得上才肯用。
// 谁把 trackOrderSQL 改成手写、或者给 album_dir_norm 的生成式改了写法，
// 计划就会悄悄退回「整库扫描 + 临时 B 树排序」——数据量小时看不出来，
// 5 万首时每次点目录多花 50 ms、翻到深页多花 300 ms。这里把它钉住。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func seedBrowseRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := model.LibraryFromObj(core.Obj{
		"tracks": core.Obj{
			// 带尾斜杠
			"k1": core.Obj{"id": "id1", "path": "/m/a/1.flac", "title": "一", "album_dir": "/music/a/b/"},
			// 反斜杠（Windows 侧扫出来的库）
			"k2": core.Obj{"id": "id2", "path": "/m/a/2.flac", "title": "二", "album_dir": `/music/a/c\d`},
			// 兄弟目录：music/ab，不能被 music/a 的前缀区间误伤
			"k3": core.Obj{"id": "id3", "path": "/m/ab/3.flac", "title": "三", "album_dir": "/music/ab"},
			// 同一目录下第二首，验证多行
			"k4": core.Obj{"id": "id4", "path": "/m/a/4.flac", "title": "四", "album_dir": "/music/a/b", "track_no": "2"},
		},
		"albums": core.Obj{}, "album_meta": core.Obj{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	return repo
}

func planLines(t *testing.T, repo *sqliteRepo, sql string, args ...interface{}) []string {
	t.Helper()
	rows, err := repo.db.Query(`EXPLAIN QUERY PLAN `+sql, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		out = append(out, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("plan rows: %v", err)
	}
	return out
}

func TestBrowseIndexesExist(t *testing.T) {
	repo := seedBrowseRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	rows, err := repo.db.Query(`PRAGMA index_list(tracks)`)
	if err != nil {
		t.Fatalf("index_list: %v", err)
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	for rows.Next() {
		var seq int
		var name string
		var unique, partial int
		var origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan index_list: %v", err)
		}
		seen[name] = true
	}
	for _, want := range []string{"idx_tracks_dir_norm", "idx_tracks_order"} {
		if !seen[want] {
			t.Fatalf("缺少索引 %s：实际 %v", want, seen)
		}
	}
	var ver int
	if err := repo.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
}

func TestDirFilterUsesGeneratedColumnIndex(t *testing.T) {
	repo := seedBrowseRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	flt := buildTrackFilter(TrackPageQuery{Dir: "/music/a", Page: 1, PageSize: 100}, false)
	if !strings.Contains(flt.where, "album_dir_norm") {
		t.Fatalf("目录条件没有走生成列：%s", flt.where)
	}
	plan := strings.Join(planLines(t, repo, `SELECT tkey FROM tracks`+flt.where+trackOrderSQL, flt.args...), " | ")
	// 命中的几十上百行再排序无所谓；关键是**不准整表扫**。
	if !strings.Contains(plan, "idx_tracks_dir_norm") {
		t.Fatalf("目录过滤没有走 album_dir_norm 索引：%s", plan)
	}
	if strings.Contains(plan, "SCAN tracks\n") || strings.HasSuffix(plan, "SCAN tracks") {
		t.Fatalf("目录过滤退回了整表扫描：%s", plan)
	}
}

// 关键词搜索不能用排序索引：命中稀疏时沿索引走要回表判完整库（5 万首 158 ms），
// 直接扫表 25 ms。反过来纯浏览/目录必须用索引，不然每次翻页都要排整库。
func TestKeywordSearchAvoidsOrderIndex(t *testing.T) {
	repo := seedBrowseRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	q := TrackPageQuery{Q: "一", Page: 1, PageSize: 100}
	flt := buildTrackFilter(q, false)
	from := trackScanFrom(q, flt)
	if from != "tracks NOT INDEXED" {
		t.Fatalf("关键词查询应扫表，实际 from=%q", from)
	}
	plan := strings.Join(planLines(t, repo, `SELECT tkey FROM `+from+flt.where+trackOrderSQL+` LIMIT 100 OFFSET 0`, flt.args...), " | ")
	if strings.Contains(plan, "idx_tracks_order") {
		t.Fatalf("关键词查询仍在走排序索引：%s", plan)
	}
	// 纯浏览不能退化成扫表 + 排序
	if got := trackScanFrom(TrackPageQuery{Page: 1, PageSize: 100}, pageFilter{}); got != "tracks" {
		t.Fatalf("纯浏览应走索引，实际 from=%q", got)
	}
	// 目录优先于关键词：目录区间先收窄，仍要索引
	dirQ := TrackPageQuery{Dir: "/music/a", Q: "一", Page: 1, PageSize: 100}
	if got := trackScanFrom(dirQ, buildTrackFilter(dirQ, false)); got != "tracks" {
		t.Fatalf("目录+关键词应走索引，实际 from=%q", got)
	}
}

func TestPageQueryUsesOrderIndex(t *testing.T) {
	repo := seedBrowseRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	plan := strings.Join(planLines(t, repo, `SELECT tkey FROM tracks`+trackOrderSQL+` LIMIT 100 OFFSET 0`), " | ")
	if !strings.Contains(plan, "idx_tracks_order") {
		t.Fatalf("翻页没有走排序索引：%s", plan)
	}
	if strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("翻页仍在排序整库：%s", plan)
	}
}

// 归一化口径：尾斜杠与反斜杠都要能被同一个 dir 前缀命中，兄弟目录不能被带进来。
func TestDirFilterNormalizationSemantics(t *testing.T) {
	repo := seedBrowseRepo(t)
	t.Cleanup(func() { _ = repo.Close() })
	res, err := repo.queryTrackPage(TrackPageQuery{Dir: "/music/a", Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if res.Total != 3 {
		t.Fatalf("music/a 下应有 3 首（b 两首 + c\\d 一首），实际 %d", res.Total)
	}
	for _, tr := range res.Tracks {
		dir := core.Str(tr["album_dir"])
		if !strings.HasPrefix(strings.ReplaceAll(dir, `\`, "/"), "/music/a/") {
			t.Fatalf("漏进了兄弟目录的记录：%s", dir)
		}
	}
	// 尾斜杠/反斜杠写法传进来也要得到同一结果
	for _, in := range []string{"/music/a/", `\music\a`} {
		again, err := repo.queryTrackPage(TrackPageQuery{Dir: in, Page: 1, PageSize: 100})
		if err != nil {
			t.Fatalf("query %q: %v", in, err)
		}
		if again.Total != 3 {
			t.Fatalf("dir=%q 应命中 3 首，实际 %d", in, again.Total)
		}
	}
}
