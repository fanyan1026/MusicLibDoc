package repo

import (
	"errors"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 损坏保护状态下，DbChange 必须在执行回调之前拒绝；不能出现「内存已改、
// 磁盘没写」的假成功。
func TestDbChangeRejectsBeforeMutationWhenCorrupt(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })

	called := false
	err := DbChange(func(_ *model.Library, ch *Change) {
		called = true
		ch.SetTrack("should-not-exist", codec.TrackFromObj(map[string]any{}))
	})
	if err == nil {
		t.Fatal("损坏保护状态下 DbChange 必须返回错误")
	}
	if called {
		t.Fatal("损坏保护状态下不得执行写入回调")
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatalf("损坏保护状态下内存曲库被改动：%v", currentDB.Tracks)
	}
}

// 正常状态下 DbChange 成功落盘，并且写进锁内当前曲库。
func TestDbChangeLandsOnCurrentDB(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})

	if err := DbChange(func(_ *model.Library, ch *Change) {
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1"}))
	}); err != nil {
		t.Fatalf("正常写库失败：%v", err)
	}
	if len(currentDB.Tracks) != 1 {
		t.Fatalf("写库后内存曲目数 = %d", len(currentDB.Tracks))
	}
}

func TestReplaceDBWithMergeRequiresExplicitFullScanRecovery(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	dbCorrupt.Store(true)
	tracks := []model.Track{{ID: "t1", Path: "/lib/t1.flac"}}
	if err := ReplaceDBWithTrackModels(&model.Library{}, tracks, nil, nil); err == nil {
		t.Fatal("普通替换不得绕过损坏保护")
	}
	if !dbCorrupt.Load() || len(currentDB.Tracks) != 0 {
		t.Fatal("被拒绝的普通替换改动了损坏状态或当前曲库")
	}
	if err := ReplaceDBWithTrackModelsForFullScan(true, &model.Library{}, tracks, nil, nil); err != nil {
		t.Fatalf("显式完整扫描恢复失败：%v", err)
	}
	if dbCorrupt.Load() || len(currentDB.Tracks) != 1 {
		t.Fatal("显式完整扫描成功后应解除保护并安装新曲库")
	}
	// 恢复必须真正整库落盘，不能因 SQLite 增量 diff 为空而只改内存。
	ResetRepo()
	got, err := activeRepo().Load()
	if err != nil {
		t.Fatalf("恢复后重新读库失败：%v", err)
	}
	if _, ok := got.Tracks["t1"]; !ok {
		t.Fatal("恢复后的曲目未写入磁盘")
	}
}

func TestCorruptRecoveryRejectsEmptyScan(t *testing.T) {
	withStoreTestState(t)
	currentDB = emptyLibrary()
	dbCorrupt.Store(true)
	err := ReplaceDBWithTrackModelsForFullScan(true, &model.Library{}, nil, nil, nil)
	if err == nil {
		t.Fatal("损坏保护下空扫描必须拒绝恢复")
	}
	if !dbCorrupt.Load() {
		t.Fatal("空扫描被拒绝后必须保持损坏保护")
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatal("空扫描被拒绝后不应替换内存曲库")
	}
	ResetRepo()
	if _, statErr := os.Stat(sqlitePathOf(dbFile)); !os.IsNotExist(statErr) {
		t.Fatalf("空扫描被拒绝后不应创建/覆写曲库文件：%v", statErr)
	}
}

// 目录读取失败/被跳过的残缺扫描即使扫到了曲目，也不能解除损坏保护覆盖曲库。
func TestCorruptRecoveryRejectsIncompleteScan(t *testing.T) {
	withStoreTestState(t)
	currentDB = emptyLibrary()
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })
	tracks := []model.Track{{ID: "t1", Path: "/lib/t1.flac"}}
	err := ReplaceDBWithTrackModelsForFullScan(false, &model.Library{}, tracks, nil, nil)
	if err == nil {
		t.Fatal("不完整的全量扫描不得解除损坏保护")
	}
	if !dbCorrupt.Load() {
		t.Fatal("被拒绝后必须保持损坏保护")
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatal("被拒绝后不应替换内存曲库")
	}
	ResetRepo()
	if _, statErr := os.Stat(sqlitePathOf(dbFile)); !os.IsNotExist(statErr) {
		t.Fatalf("被拒绝后不应创建/覆写曲库文件：%v", statErr)
	}
}

// 用户看过坏路径清单并二次确认后，允许强制恢复；不完整错误仍保留可识别哨兵，
// 空曲库保护不被强制恢复绕过。
func TestCorruptRecoveryForceBypassesIncomplete(t *testing.T) {
	withStoreTestState(t)
	currentDB = emptyLibrary()
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })
	tracks := []model.Track{{ID: "t1", Path: "/lib/t1.flac"}}
	err := ReplaceDBWithTrackModelsForFullScan(false, &model.Library{}, tracks, nil, nil)
	if !errors.Is(err, ErrCorruptRecoveryIncomplete) {
		t.Fatalf("不完整拒绝应带 ErrCorruptRecoveryIncomplete 哨兵：%v", err)
	}
	if err := ReplaceDBWithTrackModelsForFullScan(false, &model.Library{}, tracks, nil, nil, true); err != nil {
		t.Fatalf("强制恢复应放行不完整扫描：%v", err)
	}
	if dbCorrupt.Load() || len(currentDB.Tracks) != 1 {
		t.Fatal("强制恢复成功后应解除保护并安装新曲库")
	}
	// 空曲库即使 force 也必须拒绝。
	dbCorrupt.Store(true)
	if err := ReplaceDBWithTrackModelsForFullScan(false, &model.Library{}, nil, nil, nil, true); err == nil {
		t.Fatal("强制恢复不得绕过空曲库保护")
	}
}
