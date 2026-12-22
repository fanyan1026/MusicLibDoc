package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 损坏保护状态下，DbChange 必须在执行回调之前拒绝；不能出现「内存已改、
// 磁盘没写」的假成功。
func TestDbChangeRejectsBeforeMutationWhenCorrupt(t *testing.T) {
	withStoreTestState(t)
	currentDB = model.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })

	called := false
	err := DbChange(func(_ *model.Library, ch *Change) {
		called = true
		ch.SetTrack("should-not-exist", model.TrackFromObj(map[string]any{}))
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
	currentDB = model.LibraryFromObj(map[string]any{"tracks": map[string]any{}})

	if err := DbChange(func(_ *model.Library, ch *Change) {
		ch.SetTrack("t1", model.TrackFromObj(map[string]any{"id": "t1"}))
	}); err != nil {
		t.Fatalf("正常写库失败：%v", err)
	}
	if len(currentDB.Tracks) != 1 {
		t.Fatalf("写库后内存曲目数 = %d", len(currentDB.Tracks))
	}
}

func TestReplaceDBWithMergeRequiresExplicitFullScanRecovery(t *testing.T) {
	withStoreTestState(t)
	currentDB = model.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	dbCorrupt.Store(true)
	tracks := []model.Track{{ID: "t1", Path: "/lib/t1.flac"}}
	if err := ReplaceDBWithTrackModels(&model.Library{}, tracks, nil, nil); err == nil {
		t.Fatal("普通替换不得绕过损坏保护")
	}
	if !dbCorrupt.Load() || len(currentDB.Tracks) != 0 {
		t.Fatal("被拒绝的普通替换改动了损坏状态或当前曲库")
	}
	if err := ReplaceDBWithTrackModelsForFullScan(&model.Library{}, tracks, nil, nil); err != nil {
		t.Fatalf("显式完整扫描恢复失败：%v", err)
	}
	if dbCorrupt.Load() || len(currentDB.Tracks) != 1 {
		t.Fatal("显式完整扫描成功后应解除保护并安装新曲库")
	}
}
