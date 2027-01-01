package repo

// 版本降级保护与 schema 完整性守卫：旧程序打开更新版本的库必须失败关闭，
// 不能切 WAL、不能让 ensureSchema 改写 schema；版本相同但缺索引/列/触发器
// 或停在旧版 FTS 触发器时必须识别为不可直接复用并自动修复。

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func seedGuardRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	repo := ftsRepo(t)
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight Sonata", "artist": "Beethoven"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatalf("seed save: %v", err)
	}
	return repo
}

func rawExecSQL(t *testing.T, path string, stmts ...string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	defer raw.Close()
	for _, stmt := range stmts {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("raw exec %q: %v", stmt, err)
		}
	}
}

func TestSchemaTooNewRefusesOpenWithoutModifyingFile(t *testing.T) {
	repo := seedGuardRepo(t)
	rawExecSQL(t, repo.path,
		`PRAGMA journal_mode=DELETE`,
		`PRAGMA user_version = 10`,
	)
	// PRAGMA journal_mode 切换后可能留下空的 WAL 附属文件，统一清掉再记录基线。
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(repo.path + suffix)
	}
	before, err := os.ReadFile(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	lib := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})

	t.Run("load", func(t *testing.T) {
		reopened := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
		_, err := reopened.Load()
		if err == nil {
			t.Fatal("更新版本的库必须拒绝打开")
		}
		if !errors.Is(err, ErrSchemaTooNew) {
			t.Fatalf("应返回 ErrSchemaTooNew，实际：%v", err)
		}
		if errors.Is(err, ErrRepoReadFail) || errors.Is(err, ErrRepoCorrupt) {
			t.Fatalf("版本过新不能归为读取失败或损坏：%v", err)
		}
	})
	t.Run("save", func(t *testing.T) {
		reopened := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
		if err := reopened.Save(nil, lib); !errors.Is(err, ErrSchemaTooNew) {
			t.Fatalf("保存到更新版本的库应返回 ErrSchemaTooNew，实际：%v", err)
		}
	})

	after, err := os.ReadFile(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("版本过新拒绝打开时不得改动库文件字节")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(repo.path + suffix); err == nil {
			t.Fatalf("版本过新拒绝打开时不得创建 WAL 附属文件 %s", suffix)
		}
	}
	raw, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var mode string
	var ver int
	if err := raw.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(mode, "delete") {
		t.Fatalf("版本过新时不得把 journal_mode 切成 WAL，实际 %q", mode)
	}
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver != 10 {
		t.Fatalf("版本号不得被降级改写，实际 v%d", ver)
	}
}

func TestSchemaTooNewOnReuseConnectionPath(t *testing.T) {
	repo := seedGuardRepo(t)
	repo.reuseConn = true
	lib := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	if err := repo.open(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repo.Close() }()
	rawExecSQL(t, repo.path, `PRAGMA user_version = 10`)

	if err := repo.Save(nil, lib); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("复用连接也应拦住版本过新，实际：%v", err)
	}
	if repo.ready.Load() {
		t.Fatal("版本过新后 ready 必须清掉，后续读写继续失败关闭")
	}
}

func TestSchemaUsableRepairsMissingSchemaParts(t *testing.T) {
	cases := []struct {
		name    string
		prepare []string
		verify  func(t *testing.T, repo *sqliteRepo)
	}{
		{
			name:    "missing index",
			prepare: []string{`DROP INDEX idx_tracks_order`},
			verify: func(t *testing.T, repo *sqliteRepo) {
				if !sqliteHasObjects(repo.db, "index", []string{"idx_tracks_order"}) {
					t.Fatal("加载后应重建 idx_tracks_order")
				}
			},
		},
		{
			name:    "missing column",
			prepare: []string{`DROP INDEX idx_tracks_lossless`, `ALTER TABLE tracks DROP COLUMN lossless_level`},
			verify: func(t *testing.T, repo *sqliteRepo) {
				if !tracksHaveColumns(repo.db, []string{"lossless_level"}) {
					t.Fatal("加载后应补齐 lossless_level 列")
				}
			},
		},
		{
			name:    "missing generated column",
			prepare: []string{`DROP INDEX idx_tracks_dir_norm`, `ALTER TABLE tracks DROP COLUMN album_dir_norm`},
			verify: func(t *testing.T, repo *sqliteRepo) {
				if !tracksHaveColumns(repo.db, []string{"album_dir_norm"}) {
					t.Fatal("加载后应补齐 album_dir_norm 生成列")
				}
				if !sqliteHasObjects(repo.db, "index", []string{"idx_tracks_dir_norm"}) {
					t.Fatal("加载后应重建 idx_tracks_dir_norm")
				}
			},
		},
		{
			name: "stale fts update trigger",
			prepare: []string{
				`DROP TRIGGER tracks_fts_au`,
				`CREATE TRIGGER tracks_fts_au AFTER UPDATE OF search_norm ON tracks BEGIN
					INSERT INTO tracks_fts(tracks_fts, rowid, search_norm) VALUES('delete', old.rowid, old.search_norm);
					INSERT INTO tracks_fts(rowid, search_norm) VALUES (new.rowid, new.search_norm);
				END`,
			},
			verify: func(t *testing.T, repo *sqliteRepo) {
				var sqlText string
				if err := repo.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='trigger' AND name='tracks_fts_au'`).Scan(&sqlText); err != nil {
					t.Fatal(err)
				}
				if !ftsUpdateTriggerCurrent(sqlText) {
					t.Fatalf("加载后应替换旧版 AU 触发器：%s", sqlText)
				}
				if got := ftsSearchTotal(t, repo, "moonlight"); got != 1 {
					t.Fatalf("只换触发器不应丢掉 FTS 索引，命中 %d", got)
				}
			},
		},
		{
			name: "fts table without triggers",
			prepare: []string{
				`DROP TRIGGER tracks_fts_ai`,
				`DROP TRIGGER tracks_fts_ad`,
				`DROP TRIGGER tracks_fts_au`,
			},
			verify: func(t *testing.T, repo *sqliteRepo) {
				hasTable, triggers, auCurrent, err := querySearchFTSState(repo.db)
				if err != nil || !hasTable || triggers != 3 || !auCurrent {
					t.Fatalf("加载后应补齐 FTS 触发器：table=%v triggers=%d au=%v err=%v", hasTable, triggers, auCurrent, err)
				}
			},
		},
		{
			name: "no fts objects accepted",
			prepare: []string{
				`DROP TRIGGER IF EXISTS tracks_fts_ai`,
				`DROP TRIGGER IF EXISTS tracks_fts_ad`,
				`DROP TRIGGER IF EXISTS tracks_fts_au`,
				`DROP TABLE IF EXISTS tracks_fts`,
			},
			verify: func(t *testing.T, repo *sqliteRepo) {
				hasTable, triggers, _, err := querySearchFTSState(repo.db)
				if err != nil {
					t.Fatal(err)
				}
				if hasTable || triggers != 0 {
					t.Fatalf("无 FTS 环境的 v9 库应保持 LIKE 回退状态不被重建：table=%v triggers=%d", hasTable, triggers)
				}
				if got := ftsSearchTotal(t, repo, "moonlight"); got != 1 {
					t.Fatalf("无 FTS 时回退 instr 应仍能搜到，命中 %d", got)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := seedGuardRepo(t)
			rawExecSQL(t, repo.path, tc.prepare...)
			if _, err := repo.Load(); err != nil {
				t.Fatalf("Load 应自动修复并成功：%v", err)
			}
			if err := repo.open(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = repo.Close() }()
			tc.verify(t, repo)
		})
	}
}

// 没有 FTS 对象时 schemaUsable 应直接认可当前库，不再跑 ensureSchema；
// 否则极简环境每次重新打开都会尝试建 FTS5 并刷 WARN。
func TestSchemaUsableAcceptsNoFTSFallback(t *testing.T) {
	repo := seedGuardRepo(t)
	rawExecSQL(t, repo.path,
		`DROP TRIGGER IF EXISTS tracks_fts_ai`,
		`DROP TRIGGER IF EXISTS tracks_fts_ad`,
		`DROP TRIGGER IF EXISTS tracks_fts_au`,
		`DROP TABLE IF EXISTS tracks_fts`,
	)
	if err := repo.open(); err != nil {
		t.Fatal(err)
	}
	ok := repo.schemaUsable(repo.db)
	_ = repo.Close()
	if !ok {
		t.Fatal("v9 库在无 FTS 对象时应判定 schema 可用")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(repo.path), "tracks.json")); !os.IsNotExist(err) {
		t.Fatalf("测试不应生成 JSON 回退文件：%v", err)
	}
}
