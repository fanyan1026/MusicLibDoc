package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepairSQLiteBadRowsBacksUpAndUnblocksFullSave(t *testing.T) {
	repo := seedPageTestRepo(t)
	db, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`UPDATE tracks SET extra_json='{broken' WHERE tkey=(SELECT tkey FROM tracks ORDER BY tkey LIMIT 1)`,
		`INSERT INTO albums(k,json) VALUES('bad-album','{broken')`,
		`INSERT INTO album_meta(k,json) VALUES('bad-meta','{broken')`,
		`INSERT INTO meta(k,v) VALUES('bad-meta-value','{broken')`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("seed bad row %q: %v", q, err)
		}
	}
	_ = db.Close()
	// 修复前：Load 会跳过坏行，并拒绝全量重写。
	broken := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	loaded, err := broken.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Tracks) != 4 || broken.loadSkipped == 0 {
		t.Fatalf("修复前应跳过坏行：tracks=%d skipped=%d", len(loaded.Tracks), broken.loadSkipped)
	}
	if _, err := os.Stat(repo.path + ".wal"); err == nil {
		// 让 checkpoint 有东西可合并且不影响断言。
		t.Log("wal exists before repair")
	}
	backup, removed, err := repairSQLiteBadRows(repo.path)
	if err != nil {
		t.Fatalf("修复失败：%v", err)
	}
	if removed != 4 {
		t.Fatalf("应删除 4 条坏行（tracks/albums/album_meta/meta 各 1），实际 %d", removed)
	}
	if !strings.Contains(filepath.Base(backup), "tracks.sqlite.bak-") {
		t.Fatalf("备份路径不符合预期：%s", backup)
	}
	// 备份必须是修复前可读的完整库（5 首曲目、坏行仍在）。
	bdb, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}
	var backupTracks int
	if err := bdb.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&backupTracks); err != nil {
		t.Fatalf("备份库不可读：%v", err)
	}
	// 备份含坏行也仍是合法 SQLite 文件，COUNT 能正常执行。
	_ = bdb.Close()
	if backupTracks != 5 {
		t.Fatalf("备份应保留修复前 5 首曲目，实际 %d", backupTracks)
	}
	// 修复后：可正常加载 4 首且不再拒绝全量保存。
	repaired := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	got, err := repaired.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks) != 4 || repaired.loadSkipped != 0 {
		t.Fatalf("修复后应加载 4 首且无跳过：tracks=%d skipped=%d", len(got.Tracks), repaired.loadSkipped)
	}
	if err := repaired.Save(nil, got); err != nil {
		t.Fatalf("修复后全量保存应成功：%v", err)
	}
}

func TestRepairSQLiteBadRowsRejectsMissingDatabase(t *testing.T) {
	if _, _, err := repairSQLiteBadRows(filepath.Join(t.TempDir(), "none.sqlite")); err == nil {
		t.Fatal("数据库不存在时应报错")
	}
}

func TestRepairSQLiteRemovesNullPrimaryKeyRows(t *testing.T) {
	repo := seedPageTestRepo(t)
	db, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`INSERT INTO tracks(tkey,extra_json) VALUES(NULL,'{}')`,
		`INSERT INTO albums(k,json) VALUES(NULL,'{}')`,
		`INSERT INTO album_meta(k,json) VALUES(NULL,'{}')`,
		`INSERT INTO meta(k,v) VALUES(NULL,'{}')`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("seed null pk row %q: %v", q, err)
		}
	}
	_ = db.Close()
	_, removed, err := repairSQLiteBadRows(repo.path)
	if err != nil {
		t.Fatalf("修复失败：%v", err)
	}
	if removed != 4 {
		t.Fatalf("应删除 4 条 NULL 主键坏行，实际 %d", removed)
	}
	check, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	for _, q := range []string{
		`SELECT COUNT(*) FROM tracks WHERE tkey IS NULL`,
		`SELECT COUNT(*) FROM albums WHERE k IS NULL`,
		`SELECT COUNT(*) FROM album_meta WHERE k IS NULL`,
		`SELECT COUNT(*) FROM meta WHERE k IS NULL`,
	} {
		var n int
		if err := check.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("NULL 主键坏行未清理：%s -> %d", q, n)
		}
	}
	repaired := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	got, err := repaired.Load()
	if err != nil {
		t.Fatalf("修复后加载失败：%v", err)
	}
	if len(got.Tracks) != 5 || repaired.loadSkipped != 0 {
		t.Fatalf("修复后应加载 5 首且无跳过：tracks=%d skipped=%d", len(got.Tracks), repaired.loadSkipped)
	}
}

func TestRepairLibraryDBMissingFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	if _, _, err := RepairLibraryDB(); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("曲库数据库不存在时应给出明确错误，实际 %v", err)
	}
}
