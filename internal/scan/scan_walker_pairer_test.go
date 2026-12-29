package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func writeWalkTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWalkerSplitsAudioAndLrc(t *testing.T) {
	root := t.TempDir()
	writeWalkTestFile(t, filepath.Join(root, "a.flac"))
	writeWalkTestFile(t, filepath.Join(root, "a.lrc"))
	writeWalkTestFile(t, filepath.Join(root, "sub", "b.mp3"))
	writeWalkTestFile(t, filepath.Join(root, "cover.jpg"))

	dis := newWalker(Config{}, nil).Discover([]string{root})
	if len(dis.badRoots) != 0 || dis.stopped {
		t.Fatalf("正常根不应有坏根或停止：bad=%v stopped=%v", dis.badRoots, dis.stopped)
	}
	if len(dis.audio) != 2 {
		t.Fatalf("音频数量错误：%v", dis.audio)
	}
	if len(dis.lrc) != 1 || dis.lrc[0] != filepath.Join(root, "a.lrc") {
		t.Fatalf("歌词数量/路径错误：%v", dis.lrc)
	}
}

func TestWalkerMarksMissingRootAndHonorsCancel(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	dis := newWalker(Config{}, nil).Discover([]string{missing})
	if len(dis.badRoots) != 1 || dis.badRoots[0] != missing {
		t.Fatalf("不存在的根应进 BadRoots：%v", dis.badRoots)
	}

	root := t.TempDir()
	writeWalkTestFile(t, filepath.Join(root, "a.flac"))
	stopped := newWalker(Config{}, func() bool { return true }).Discover([]string{root})
	if !stopped.stopped {
		t.Fatal("取消后应标记 stopped，不能把半份结果当完整扫描")
	}
}

func TestPairerExactVersionAndSingleAudioFallback(t *testing.T) {
	base := t.TempDir()
	dir1 := filepath.Join(base, "d1")
	dir2 := filepath.Join(base, "d2")
	dir3 := filepath.Join(base, "d3")
	a1 := filepath.Join(dir1, "01 - 晴天.flac")
	a2 := filepath.Join(dir2, "晴天 (Live).flac")
	a3 := filepath.Join(dir3, "c.flac")
	a4 := filepath.Join(dir3, "d.flac")
	l1 := filepath.Join(dir1, "01 - 晴天.lrc")
	l2 := filepath.Join(dir2, "晴天.lrc")
	l3 := filepath.Join(dir3, "c.lrc")

	p := pairer{}.Pair([]string{a1, a2, a3, a4}, []string{l1, l2, l3})
	if p.LrcByAudio[a1] != l1 {
		t.Fatalf("同名歌词未配上：%v", p.LrcByAudio)
	}
	if p.LrcByAudio[a2] != l2 {
		t.Fatalf("去版本名后未配上：%v", p.LrcByAudio)
	}
	if p.LrcByAudio[a3] != l3 {
		t.Fatalf("同名歌词未配上：%v", p.LrcByAudio)
	}
	if _, ok := p.LrcByAudio[a4]; ok {
		t.Fatalf("目录里有两首音频时不应启用单曲兜底：%v", p.LrcByAudio)
	}
	if !p.UsedLrc[l1] || !p.UsedLrc[l2] || !p.UsedLrc[l3] {
		t.Fatalf("已配对歌词应标记占用：%v", p.UsedLrc)
	}
}

func TestPairerSingleAudioLeftoverLrc(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	lrc := filepath.Join(dir, "别的名字.lrc")
	p := pairer{}.Pair([]string{audio}, []string{lrc})
	if p.LrcByAudio[audio] != lrc {
		t.Fatalf("单曲目录的唯一歌词应兜底配对：%v", p.LrcByAudio)
	}
}

func TestPairerMatchesNFDAndNFCFilenames(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "Caf\u00e9.flac") // NFC
	lrc := filepath.Join(dir, "Cafe\u0301.lrc")   // NFD
	p := pairer{}.Pair([]string{audio}, []string{lrc})
	if p.LrcByAudio[audio] != lrc {
		t.Fatalf("NFC/NFD 文件名不同规范化形式也应配对：%v", p.LrcByAudio)
	}
}

func TestPairerDoesNotReuseOneLrc(t *testing.T) {
	dir := t.TempDir()
	a1 := filepath.Join(dir, "a.flac")
	a2 := filepath.Join(dir, "b.flac")
	lrc := filepath.Join(dir, "a.lrc")
	p := pairer{}.Pair([]string{a1, a2}, []string{lrc})
	if p.LrcByAudio[a1] != lrc {
		t.Fatalf("a 应配到 a.lrc：%v", p.LrcByAudio)
	}
	if _, ok := p.LrcByAudio[a2]; ok {
		t.Fatalf("同一份歌词不能配给两首：%v", p.LrcByAudio)
	}
}
