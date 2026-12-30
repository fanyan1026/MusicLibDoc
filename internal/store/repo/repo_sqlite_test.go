package repo

// 存储层架构测试：验证「迁移一次」「增量只写变化行」「未改记录不丢」「回退开关」。
// 这些行为是后续所有功能的地基，比 UI 更需要回归保护。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func withRepo(t *testing.T, mode string) string {
	t.Helper()
	oldMode := os.Getenv("MUSICLIB_STORE")
	if mode == "" {
		_ = os.Unsetenv("MUSICLIB_STORE")
	} else {
		_ = os.Setenv("MUSICLIB_STORE", mode)
	}
	dir := t.TempDir()
	oldFile := dbFile
	dbFile = filepath.Join(dir, "tracks.json")
	ResetRepo()
	t.Cleanup(func() {
		ResetRepo()
		dbFile = oldFile
		if oldMode == "" {
			_ = os.Unsetenv("MUSICLIB_STORE")
		} else {
			_ = os.Setenv("MUSICLIB_STORE", oldMode)
		}
	})
	return dir
}

func writeJSONFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigratesJSONOnceAndKeepsBackup(t *testing.T) {
	dir := withRepo(t, "")
	writeJSONFile(t, dbFile, `{"updated":1,"tracks":{"x":{"id":"x"}},"albums":{},"album_meta":{},"orphans":[]}`)

	if _, err := os.Stat(filepath.Join(dir, "tracks.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("迁移前不应存在 sqlite 文件")
	}
	db, err := activeRepo().Load()
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if _, ok := db.Tracks["x"]; !ok {
		t.Fatalf("迁移后曲目丢失: %v", db)
	}
	if RepoMode() != "sqlite" {
		t.Fatalf("默认应为 sqlite，实际 %q", RepoMode())
	}
	// 旧文件必须留档，不能删。
	if _, err := os.Stat(dbFile); !os.IsNotExist(err) {
		t.Fatalf("迁移后 tracks.json 应改名留档")
	}
	matches, _ := filepath.Glob(dbFile + ".migrated-*")
	if len(matches) != 1 {
		t.Fatalf("应有且仅有一个 .migrated-* 留档，实际 %v", matches)
	}
	// 留档内容必须可读回，等于原数据。
	b, rerr := os.ReadFile(matches[0])
	if rerr != nil {
		t.Fatal(rerr)
	}
	var old map[string]any
	if uerr := json.Unmarshal(b, &old); uerr != nil {
		t.Fatalf("留档文件不可解析: %v", uerr)
	}
	if _, ok := codec.LibraryFromObj(old).Tracks["x"]; !ok {
		t.Fatalf("留档内容与原库不一致")
	}

	// 第二次 Load 不应再迁移，也不能丢数据。
	ResetRepo()
	db2, err := activeRepo().Load()
	if err != nil || len(db2.Tracks) != 1 {
		t.Fatalf("二次加载异常: err=%v tracks=%v", err, db2.Tracks)
	}
}

// 迁移成功后即使旧 tracks.json 因改名失败残留，用户主动清空曲库后重启
// 也不能把它当成「漏迁移」再导入一遍旧曲库。
func TestClearedLibraryDoesNotReviveResidualJSON(t *testing.T) {
	withRepo(t, "")
	writeJSONFile(t, dbFile, `{"updated":1,"tracks":{"old":{"id":"old","path":"/m/old.flac"}}}`)
	if _, err := activeRepo().Load(); err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	matches, _ := filepath.Glob(dbFile + ".migrated-*")
	if len(matches) != 1 {
		t.Fatalf("缺少迁移留档: %v", matches)
	}
	oldJSON, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	// 模拟迁移后改名旧 JSON 失败、tracks.json 仍留在原路径。
	if err := os.WriteFile(dbFile, oldJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	ResetRepo()
	got, err := activeRepo().Load()
	if err != nil || len(got.Tracks) != 1 {
		t.Fatalf("读取已迁移曲库失败: err=%v tracks=%v", err, got.Tracks)
	}
	empty := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	if err := activeRepo().Save(nil, empty); err != nil {
		t.Fatalf("清空曲库失败: %v", err)
	}
	ResetRepo()
	after, err := activeRepo().Load()
	if err != nil {
		t.Fatalf("清空后加载失败: %v", err)
	}
	if len(after.Tracks) != 0 {
		t.Fatalf("残留的 tracks.json 复活了已清空曲库: %v", after.Tracks)
	}
	if _, serr := os.Stat(dbFile); serr != nil {
		t.Fatalf("残留 tracks.json 不应被消费/移除: %v", serr)
	}
}

func TestSaveWritesOnlyChangedRows(t *testing.T) {
	withRepo(t, "")
	wait := codec.LibraryFromObj(map[string]any{
		"updated": 1,
		"tracks": map[string]any{
			"a": map[string]any{"id": "a", "path": "/m/a.mp3"},
			"b": map[string]any{"id": "b", "path": "/m/b.mp3"},
		},
		"albums": map[string]any{},
	})
	if err := activeRepo().Save(nil, wait); err != nil {
		t.Fatal(err)
	}

	next := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"a": map[string]any{"id": "a", "path": "/m/a.mp3"},                // 未改
			"b": map[string]any{"id": "b", "path": "/m/b.mp3", "title": "改过"}, // 变了
			"c": map[string]any{"id": "c", "path": "/m/c.mp3"},                // 新增
		},
		"albums": map[string]any{},
	})
	if err := activeRepo().Save(wait, next); err != nil {
		t.Fatal(err)
	}

	// 差集应当只包含 b（改）和 c（增），不含 a。
	ch := diffDB(wait, next)
	if _, ok := ch.Tracks["a"]; ok {
		t.Fatalf("未改动的曲目不应进入差集")
	}
	if _, ok := ch.Tracks["b"]; !ok {
		t.Fatalf("改动曲目未进入差集")
	}
	if _, ok := ch.Tracks["c"]; !ok {
		t.Fatalf("新增曲目未进入差集")
	}

	ResetRepo()
	got, err := activeRepo().Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks) != 3 {
		t.Fatalf("保存后应有 3 首，实际 %d: %v", len(got.Tracks), got.Tracks)
	}
	if got.Tracks["b"].Title != "改过" {
		t.Fatalf("改动未落盘")
	}
	if got.Tracks["a"].Path != "/m/a.mp3" {
		t.Fatalf("未改记录被破坏")
	}
}

func TestSaveDeletesRemovedRows(t *testing.T) {
	withRepo(t, "")
	wait := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{"a": map[string]any{"id": "a"}, "b": map[string]any{"id": "b"}}})
	if err := activeRepo().Save(nil, wait); err != nil {
		t.Fatal(err)
	}
	next := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{"a": map[string]any{"id": "a"}}})
	ch := diffDB(wait, next)
	if v, ok := ch.Tracks["b"]; !ok || v != nil {
		t.Fatalf("删除的记录应以 nil 进入差集，实际 %v", ch.Tracks)
	}
	if err := activeRepo().Save(wait, next); err != nil {
		t.Fatal(err)
	}
	ResetRepo()
	got, err := activeRepo().Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Tracks["b"]; ok {
		t.Fatalf("删除的记录仍在库中")
	}
}

func TestJSONFallbackByEnv(t *testing.T) {
	dir := withRepo(t, "json")
	writeJSONFile(t, dbFile, `{"updated":1,"tracks":{"x":{"id":"x"}}}`)
	db, err := activeRepo().Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := db.Tracks["x"]; !ok {
		t.Fatalf("JSON 回退实现没读到曲目")
	}
	if RepoMode() != "json" {
		t.Fatalf("MUSICLIB_STORE=json 时应为 json，实际 %q", RepoMode())
	}
	// 回退时不应产生 sqlite 文件。
	if _, err := os.Stat(filepath.Join(dir, "tracks.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("JSON 模式不应创建 sqlite 文件")
	}
}

func TestCorruptJSONIsBackedUpBeforeMigration(t *testing.T) {
	withRepo(t, "")
	writeJSONFile(t, dbFile, `{"tracks":[]}`)
	_, err := activeRepo().Load()
	if err == nil {
		t.Fatal("结构异常应返回 ErrRepoCorrupt")
	}
	if !errors.Is(err, ErrRepoCorrupt) {
		t.Fatalf("错误类型应为 ErrRepoCorrupt，实际 %v", err)
	}
	bak, berr := activeRepo().BackupCorrupt()
	if berr != nil {
		t.Fatalf("留档失败: %v", berr)
	}
	if _, serr := os.Stat(bak); serr != nil {
		t.Fatalf("留档文件不存在: %v", serr)
	}
	if _, serr := os.Stat(dbFile); !os.IsNotExist(serr) {
		t.Fatalf("损坏的 tracks.json 应已改名")
	}
}

func TestDiffDBIgnoresMetaNoise(t *testing.T) {
	prev := codec.LibraryFromObj(map[string]any{"updated": 1, "tracks": map[string]any{}, "stats": map[string]any{"n": 1}})
	next := codec.LibraryFromObj(map[string]any{"updated": 2, "tracks": map[string]any{}, "stats": map[string]any{"n": 1}})
	ch := diffDB(prev, next)
	if _, ok := ch.MetaSet["stats"]; ok {
		t.Fatalf("未变的 stats 不应进入差集")
	}
	if _, ok := ch.MetaSet["updated"]; !ok {
		t.Fatalf("变化的 updated 应进入差集")
	}
}

// 迁移计数必须和 saveAll 同口径：tracks / albums / album_meta 三张表条目总数。
func TestCountDBRowsMatchesTypedTables(t *testing.T) {
	db := codec.LibraryFromObj(map[string]any{
		"tracks":     map[string]any{"x": map[string]any{"id": "x"}, "y": map[string]any{"id": "y"}},
		"albums":     map[string]any{"a": map[string]any{"name": "A"}},
		"album_meta": map[string]any{"legacy": map[string]any{"name": "旧"}},
	})
	if got := countDBRows(db); got != 4 {
		t.Fatalf("应统计三张表全部条目，实际 %d", got)
	}
}

// 首次分页早于 Load：建表/迁移要搬出 dbMu 读锁，否则 DDL 期间所有写请求
// 一起被挡住。这里断言这条路径能自己建好 schema 并返回空页。
func TestTrackPageBeforeFirstLoad(t *testing.T) {
	dir := withRepo(t, "sqlite")
	if _, err := os.Stat(filepath.Join(dir, "tracks.sqlite")); err == nil {
		t.Fatal("前置条件：库文件不应已存在")
	}
	res, err := TrackPage(TrackPageQuery{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("首次分页应能自建 schema：%v", err)
	}
	if len(res.Tracks) != 0 || res.Total != 0 {
		t.Fatalf("空库应返回空页：tracks=%d total=%d", len(res.Tracks), res.Total)
	}
	// 建表后 Load 必须正常，不能因为提前建过库而读到半份结构。
	if db := loadDB(); db == nil {
		t.Fatal("首次分页后 loadDB 返回 nil")
	}
}

// 服务进程开启连接复用后，分页查询应复用同一个连接，不再每次 open/PRAGMA/schema 校验。
func TestSqliteRepoConnectionReuseKeepsHandle(t *testing.T) {
	dir := t.TempDir()
	r := &sqliteRepo{
		path:      filepath.Join(dir, "tracks.sqlite"),
		jsonPath:  filepath.Join(dir, "tracks.json"),
		reuseConn: true,
	}
	t.Cleanup(func() { _ = r.Close() })
	seed := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "晴天", "artist": "周杰伦"},
			"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "七里香", "artist": "周杰伦"},
		},
	})
	if err := r.Save(nil, seed); err != nil {
		t.Fatalf("保存初始曲库失败：%v", err)
	}
	if r.db == nil || r.fileID == nil {
		t.Fatalf("复用模式保存后应保留连接与文件身份：db=%v fileID=%v", r.db, r.fileID)
	}
	firstDB := r.db
	for i := 0; i < 2; i++ {
		res, err := r.queryTrackPage(TrackPageQuery{Q: "周杰伦", Page: 1, PageSize: 10})
		if err != nil || res.Total != 2 {
			t.Fatalf("第 %d 次分页失败：err=%v total=%d", i+1, err, res.Total)
		}
		if r.db != firstDB {
			t.Fatalf("复用模式不应重建连接：第 %d 次查询后句柄变化", i+1)
		}
	}
	if err := r.SaveChange(seed, &Change{
		Tracks: map[string]*model.Track{"k3": {ID: "id3", Path: "/m/3.flac", Title: "夜曲"}},
	}); err != nil {
		t.Fatalf("复用连接增量写入失败：%v", err)
	}
	if r.db != firstDB {
		t.Fatal("复用模式写入后不应重建连接")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("关闭失败：%v", err)
	}
	if r.db != nil || r.fileID != nil {
		t.Fatal("Close 后应清空连接与文件身份")
	}
}

// 默认（测试直接构造）仍保持用完即关，避免 Windows 临时目录被占住。
func TestSqliteRepoDefaultClosesAfterOp(t *testing.T) {
	dir := t.TempDir()
	r := &sqliteRepo{
		path:     filepath.Join(dir, "tracks.sqlite"),
		jsonPath: filepath.Join(dir, "tracks.json"),
	}
	seed := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "晴天"},
		},
	})
	if err := r.Save(nil, seed); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	if r.db != nil {
		t.Fatal("非复用模式操作结束后不应保留连接")
	}
}
