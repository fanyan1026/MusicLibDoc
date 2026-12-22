package store

// 关键词检索的归一化守卫（r22 审核轮 P2-02）。
// SQLite 的 lower() 只折叠 ASCII，用它能存的「ДДТ」小写关键词搜不到；这里要求
// 大小写不敏感在 Unicode 上成立，并且与 JSON 回退（Go strings.ToLower）同结果。

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func seedSearchRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := model.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "ДДТ", "artist": "Кино"},
			"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "Über Alles", "artist": "Ärzte"},
			"k3": map[string]any{"id": "id3", "path": "/m/3.flac", "title": "ΓΕΙΑ ΣΟΥ", "artist": "Ελένη"},
			"k4": map[string]any{"id": "id4", "path": "/m/4.flac", "title": "东京事変", "artist": "椎名林檎"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	return repo
}

func TestTrackSearchUnicodeCaseInsensitive(t *testing.T) {
	repo := seedSearchRepo(t)
	cases := []struct {
		q    string
		want int
	}{
		{"ддт", 1},   // 俄文：小写关键词命中大写标题
		{"ДДТ", 1},   // 大写关键词同样命中
		{"über", 1},  // 德文变音
		{"ärzte", 1}, // 只命中艺人
		{"γεια", 1},  // 希腊文
		{"东京", 1},    // 中文无大小写，只验证没被改坏
		{"不存在的关键词", 0},
	}
	for _, c := range cases {
		page, err := repo.queryTrackPage(TrackPageQuery{Q: c.q, Page: 1, PageSize: 50})
		if err != nil {
			t.Fatalf("query %q: %v", c.q, err)
		}
		if page.Total != c.want {
			t.Errorf("搜索 %q 命中 %d，期望 %d", c.q, page.Total, c.want)
		}
	}
}

// 旧库（v5，没有 search_norm 列）打开后必须补列并回填，不能整库搜不到。
func TestTrackSearchBackfillsLegacyRows(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	repo := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	// 造一条「旧库」记录：列存在但值为 NULL，并退回 v5。
	if _, err := repo.db.Exec(`INSERT INTO tracks(tkey,id,path,title,artist,extra_json)
		VALUES('old1','id9','/m/9.flac','ДДТ','Кино','{}')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := repo.db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatalf("version: %v", err)
	}
	if err := repo.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	defer reopened.Close()
	page, err := reopened.queryTrackPage(TrackPageQuery{Q: "ддт", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("旧库回填后应命中 1 首，实际 %d", page.Total)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("reopen raw: %v", err)
	}
	defer raw.Close()
	var ver int
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
}

// 检索列要折全角（P2-06 同一口径）：全角标签既要用 ASCII 关键词搜到，也要用全角搜到。
func TestTrackSearchFoldsWidth(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := model.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"w1": map[string]any{"id": "w1", "path": "/m/w1.flac", "title": "ＴＯＫＹＯ", "artist": "ＤＲＥＡＭ"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	for _, q := range []string{"tokyo", "TOKYO", "ＴＯＫＹＯ", "dream", "ＤＲＥＡＭ"} {
		page, err := repo.queryTrackPage(TrackPageQuery{Q: q, Page: 1, PageSize: 10})
		if err != nil {
			t.Fatalf("query %q: %v", q, err)
		}
		if page.Total != 1 {
			t.Errorf("搜索 %q 命中 %d，期望 1", q, page.Total)
		}
	}
}

// v6 的 search_norm 落的是折叠前的值（非 NULL），升到 v7 必须全表重算，不能只补 NULL。
func TestSearchNormRebuiltOnV6Upgrade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	repo := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	// 直接写一条「v6 口径」的行：search_norm 是小写但没折全角。
	if _, err := repo.db.Exec(`INSERT INTO tracks(tkey,id,path,title,artist,search_norm,extra_json)
		VALUES('w2','id2','/m/w2.flac','ＴＯＫＹＯ','ＤＲＥＡＭ','ｔｏｋｙｏ ｄｒｅａｍ','{}')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := repo.db.Exec(`PRAGMA user_version = 6`); err != nil {
		t.Fatalf("version: %v", err)
	}
	if err := repo.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	defer reopened.Close()
	page, err := reopened.queryTrackPage(TrackPageQuery{Q: "tokyo", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("v6 升级后按 ASCII 关键词应命中 1 首，实际 %d", page.Total)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("reopen raw: %v", err)
	}
	defer raw.Close()
	var ver int
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
	var norm string
	if err := raw.QueryRow(`SELECT search_norm FROM tracks WHERE tkey='w2'`).Scan(&norm); err != nil {
		t.Fatalf("read norm: %v", err)
	}
	if !strings.Contains(norm, "tokyo") || strings.Contains(norm, "ｔ") {
		t.Fatalf("v7 重算后的 search_norm 应已折半角，实际 %q", norm)
	}
}
