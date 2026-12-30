package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestWriterAssemblesFinalResult(t *testing.T) {
	wireScanHooks(t)
	dis := discovery{
		audio: []string{"/m/a.flac", "/m/b.flac"},
		lrc:   []string{"/m/a.lrc", "/m/orphan.lrc"},
	}
	tracks := []model.Track{
		{ID: "a", Path: "/m/a.flac", LrcPath: "/m/a.lrc", Scan: state.Scan{Status: "ok", Reused: true}},
		{ID: "b", Path: "/m/b.flac", Scan: state.Scan{Status: "ok", Reused: false}},
	}
	dirty := map[string]bool{}
	res := newScanWriter(false, false).Write(writerInput{
		Tracks:       tracks,
		Dirty:        dirty,
		discovery:    dis,
		UsedLrc:      map[string]bool{"/m/a.lrc": true},
		AliasCarried: map[string]string{"a": "old-a"},
	})
	if !res.ChangedIDs["b"] {
		t.Fatalf("未复用曲目必须写入 ChangedIDs：%v", res.ChangedIDs)
	}
	if len(res.Orphans) != 1 || res.Orphans[0] != "/m/orphan.lrc" {
		t.Fatalf("孤儿歌词错误：%v", res.Orphans)
	}
	if res.AliasCarried["a"] != "old-a" {
		t.Fatalf("别名迁移表丢失：%v", res.AliasCarried)
	}
	if res.Stats["audio"] != 2 || res.Stats["lrc"] != 2 || res.Stats["paired"] != 1 {
		t.Fatalf("统计数字错误：%v", res.Stats)
	}
	if len(dirty) != 0 {
		t.Fatalf("Writer 不应改写调用方的 dirty 集合：%v", dirty)
	}
}

func TestWriterPreservesStoppedAndBadRoots(t *testing.T) {
	wireScanHooks(t)
	dis := discovery{
		audio:    []string{"/m/a.flac"},
		badRoots: []string{"/m/missing"},
		stopped:  true,
	}
	res := newScanWriter(true, false).Write(writerInput{
		Tracks:    []model.Track{{ID: "a", Path: "/m/a.flac", Scan: state.Scan{Reused: false}}},
		discovery: dis,
	})
	if !res.Stopped {
		t.Fatal("停止状态必须传递到 ScanResult")
	}
	if len(res.BadRoots) != 1 || res.BadRoots[0] != "/m/missing" {
		t.Fatalf("坏根必须传递到 ScanResult：%v", res.BadRoots)
	}
	if res.Stats["full"] != true {
		t.Fatalf("full 模式必须进统计：%v", res.Stats)
	}
}

func TestWriterReadsStopAfterFinalize(t *testing.T) {
	wireScanHooks(t)
	called := false
	res := newScanWriter(false, false).Write(writerInput{
		Tracks:    []model.Track{{ID: "a", Path: "/m/a.flac", Scan: state.Scan{Reused: false}}},
		discovery: discovery{audio: []string{"/m/a.flac"}},
		ShouldStop: func() bool {
			called = true
			return true
		},
	})
	if !called {
		t.Fatal("Writer 必须在收口后读取停止信号")
	}
	if !res.Stopped {
		t.Fatal("收口期间到达的停止信号必须进入结果，禁止封面 flush")
	}
}
