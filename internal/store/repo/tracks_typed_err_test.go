package repo

import (
	"errors"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func assertNoLibraryFile(t *testing.T) {
	t.Helper()
	ResetRepo()
	if _, statErr := os.Stat(sqlitePathOf(dbFile)); !os.IsNotExist(statErr) {
		t.Fatalf("放弃提交不应创建/改写曲库文件：%v", statErr)
	}
}

// 写库锁内的合并回调返回错误时必须放弃提交：不写盘、不改内存、不推进版本。
func TestReplaceDBWithTrackModelsMergingAbortsOnMergeError(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{},
		"albums": map[string]any{},
	})
	beforeVersion := DataVersion()
	sentinel := errors.New("lease lost")
	next := &model.Library{}
	tracks := []model.Track{{ID: "t1", Path: "/music/t1.flac"}}

	err := ReplaceDBWithTrackModelsMerging(next, tracks, map[string]bool{"t1": true},
		func(cur, next *model.Library) ([]model.Track, error) {
			return nil, sentinel
		},
		func(cur, next *model.Library, ch *Change) error {
			t.Fatal("mergeTracks 失败后不应再执行 merge")
			return nil
		})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回 mergeTracks 的错误，实际 %v", err)
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatalf("放弃提交后内存曲库不应变化：%v", currentDB.Tracks)
	}
	if DataVersion() != beforeVersion {
		t.Fatalf("放弃提交不应推进数据版本：%d -> %d", beforeVersion, DataVersion())
	}
	assertNoLibraryFile(t)
}

// merge 阶段（曲目变更已登记到内存 ch 后）返回错误，同样整批放弃，不能部分落盘。
func TestReplaceDBWithTrackModelsMergingAbortsOnMergeMetaError(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{},
		"albums": map[string]any{},
	})
	beforeVersion := DataVersion()
	sentinel := errors.New("lease lost before save")
	next := &model.Library{}
	tracks := []model.Track{{ID: "t1", Path: "/music/t1.flac"}}

	err := ReplaceDBWithTrackModelsMerging(next, tracks, map[string]bool{"t1": true},
		func(cur, next *model.Library) ([]model.Track, error) {
			return tracks, nil
		},
		func(cur, next *model.Library, ch *Change) error {
			return sentinel
		})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回 merge 的错误，实际 %v", err)
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatalf("放弃提交后内存曲库不应变化：%v", currentDB.Tracks)
	}
	if DataVersion() != beforeVersion {
		t.Fatalf("放弃提交不应推进数据版本：%d -> %d", beforeVersion, DataVersion())
	}
	assertNoLibraryFile(t)
}

// DbTracksChangeErr 回调已登记改动后返回错误，也必须丢弃整批变更。
func TestDbTracksChangeErrAbortsAndDiscardsChanges(t *testing.T) {
	withStoreTestState(t)
	currentDB = codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}})
	beforeVersion := DataVersion()
	sentinel := errors.New("fenced")

	err := DbTracksChangeErr(func(_ *model.Library, _ []model.Track, ch *Change) error {
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "path": "/music/t1.flac"}))
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回回调错误，实际 %v", err)
	}
	if len(currentDB.Tracks) != 0 {
		t.Fatalf("放弃提交后内存曲库不应变化：%v", currentDB.Tracks)
	}
	if DataVersion() != beforeVersion {
		t.Fatalf("放弃提交不应推进数据版本：%d -> %d", beforeVersion, DataVersion())
	}
	assertNoLibraryFile(t)
}
