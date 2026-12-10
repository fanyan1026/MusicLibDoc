package scan

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// wireScanHooks 注入生产环境由 main 提供的回调。缺省时扫描包不会反向依赖
// fix/match/store，但测试直接调用 ScanLibraryIn 必须自己补最小实现。
func wireScanHooks(t *testing.T) {
	t.Helper()
	oldLog, oldClone, oldManual := Logf, CloneObj, ApplyManual
	oldManualOf := ManualOf
	oldVerdict, oldCompare, oldTracks, oldMeta := ApplyVerdict, ApplyCompare, TrackList, LoadAlbumMeta
	t.Cleanup(func() {
		Logf, CloneObj, ApplyManual = oldLog, oldClone, oldManual
		ManualOf = oldManualOf
		ApplyVerdict, ApplyCompare, TrackList, LoadAlbumMeta = oldVerdict, oldCompare, oldTracks, oldMeta
	})
	Logf = func(level, msg string) { t.Logf("[%s] %s", level, msg) }
	CloneObj = func(src Obj) Obj { return core.CloneObj(src) }
	ManualOf = func(rec Obj) Obj { return nil }
	ApplyManual = func(rec Obj, manual, recManual Obj) Obj { return rec }
	ApplyVerdict = func(rec Obj, rules string) bool { return false }
	ApplyCompare = func(rec Obj, rules string) bool { return false }
	TrackList = func() []Obj { return nil }
	LoadAlbumMeta = func() Obj { return Obj{} }
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanLibraryInTempDir(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	album := filepath.Join(root, "周杰伦", "七里香")
	writeFile(t, filepath.Join(album, "01 - 晴天.flac"), "")
	writeFile(t, filepath.Join(album, "01 - 晴天.lrc"), "[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	writeFile(t, filepath.Join(album, "02 - 七里香.flac"), "")
	writeFile(t, filepath.Join(root, "孤儿.lrc"), "[00:01.00]无人认领")

	res := ScanLibraryIn(Obj{"bi": "zh"}, Obj{}, true, []string{root}, nil, nil)
	if len(res.Tracks) != 2 {
		t.Fatalf("曲目数=%d，应为 2；stats=%v", len(res.Tracks), res.Stats)
	}
	if res.Stats["audio"] != 2 || res.Stats["lrc"] != 2 || res.Stats["paired"] != 1 || res.Stats["missing"] != 1 {
		t.Fatalf("统计不符: %v", res.Stats)
	}
	if len(res.Orphans) != 1 || filepath.Base(res.Orphans[0]) != "孤儿.lrc" {
		t.Fatalf("孤儿歌词=%v", res.Orphans)
	}
	if len(res.BadRoots) != 0 || res.Stopped {
		t.Fatalf("不应有坏根或停止: bad=%v stopped=%v", res.BadRoots, res.Stopped)
	}
	var paired int
	for _, tr := range res.Tracks {
		if tr["lrc_path"] != "" {
			paired++
			if got := tr["lrc_name"]; got != "01 - 晴天.lrc" {
				t.Fatalf("配对文件名=%v", got)
			}
		}
	}
	if paired != 1 {
		t.Fatalf("配对曲目=%d", paired)
	}
}

func TestAudioReadFailedUsesKeyPresence(t *testing.T) {
	if !AudioReadFailed(Obj{audioReadErrorKey: ""}) {
		t.Fatal("空错误消息也必须算读音频失败，不能按字符串非空判断")
	}
	if AudioReadFailed(Obj{}) {
		t.Fatal("没有标记的记录不应算失败")
	}
}

func TestEmbeddedCoverMemoRejectsDeletedFile(t *testing.T) {
	root := t.TempDir()
	audio := filepath.Join(root, "a.flac")
	writeFile(t, audio, "not-audio")
	st, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	statKey := audio + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	stale := filepath.Join(root, "deleted.jpg")
	embeddedCoverMemo.Store(statKey, stale)
	t.Cleanup(CoverExistsClear)

	// 无效音频不会生成新封面，关键是绝不能直接返回 memo 里的已删除路径。
	if got := ensureEmbeddedCoverFromAudio(Obj{"path": audio}); got == stale {
		t.Fatal("memo 中的文件已删除时不得继续返回旧路径")
	}
	embeddedCoverMemo.Store("memo-key", "memo-value")
	CoverExistsClear()
	if _, ok := embeddedCoverMemo.Load("memo-key"); ok {
		t.Fatal("CoverExistsClear 应同时清空 embeddedCoverMemo")
	}
}

func TestScanLibraryInBadRootAndCancel(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.flac"), "")
	missing := filepath.Join(root, "not-exist")
	res := ScanLibraryIn(Obj{}, Obj{}, true, []string{missing, root}, nil, nil)
	if len(res.BadRoots) != 1 || res.BadRoots[0] != missing {
		t.Fatalf("坏根=%v", res.BadRoots)
	}
	if len(res.Tracks) != 1 {
		t.Fatalf("坏根不应阻止其它目录扫描: %d", len(res.Tracks))
	}

	res = ScanLibraryIn(Obj{}, Obj{}, true, []string{root}, nil, func() bool { return true })
	if !res.Stopped || len(res.Tracks) != 0 {
		t.Fatalf("应停止且无结果: stopped=%v tracks=%d", res.Stopped, len(res.Tracks))
	}
}
