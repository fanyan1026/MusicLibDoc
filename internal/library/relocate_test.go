package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRelocateFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPickRelocated(t *testing.T) {
	hits := []string{
		`/vol1/music/王力宏/2000 - 永远的第一天/03. 王力宏 - 龙的传人.flac`,
		`/vol1/music/王力宏/2002 - Evolution/26. 王力宏 - 龙的传人.flac`,
	}
	cases := []struct {
		name     string
		albumDir string
		want     string
	}{
		{"按专辑目录basename精确匹配", `/vol1/music/王力宏/2002 - Evolution`, hits[1]},
		{"专辑目录名是父目录子串", `Evolution`, hits[1]},
		{"繁简归一后匹配", `/vol1/music/王力宏/2000 - 永远的第壹天`, ""},
		{"无匹配不猜", `/vol1/music/其他/未知专辑`, ""},
		{"空目录不猜", ``, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pickRelocated(hits, c.albumDir); got != c.want {
				t.Errorf("pickRelocated(%q)=%q，应为 %q", c.albumDir, got, c.want)
			}
		})
	}
}

func TestPickRelocatedSimplified(t *testing.T) {
	hits := []string{`/vol1/music/孙燕姿/2006 - My Story/01 孫燕姿 - 雨天.flac`}
	if got := pickRelocated(hits, `/vol1/music/孙燕姿/2006 - My Story`); got != hits[0] {
		t.Errorf("繁简归一应选中唯一候选，得到 %q", got)
	}
}

func TestPickRelocatedRejectsAmbiguousMatches(t *testing.T) {
	// 两个不同歌手目录都有同名专辑目录：精确 basename 命中两条，不能选第一条。
	dupExact := []string{
		`/vol1/music/歌手A/精选/01 歌.flac`,
		`/vol1/music/歌手B/精选/01 歌.flac`,
	}
	if got := pickRelocated(dupExact, `/vol1/music/旧目录/精选`); got != "" {
		t.Fatalf("精确匹配多个候选应返回空，得到 %q", got)
	}
	// 无精确匹配，包含匹配命中两条同样不能猜。
	dupLoose := []string{
		`/vol1/music/歌手A/2001 - 精选集/01 歌.flac`,
		`/vol1/music/歌手B/2002 - 精选集/01 歌.flac`,
	}
	if got := pickRelocated(dupLoose, `精选`); got != "" {
		t.Fatalf("包含匹配多个候选应返回空，得到 %q", got)
	}
	// 精确唯一优先于包含匹配。
	mixed := []string{
		`/vol1/music/歌手A/精选/01 歌.flac`,
		`/vol1/music/歌手B/2002 - 精选集/01 歌.flac`,
	}
	if got := pickRelocated(mixed, `精选`); got != mixed[0] {
		t.Fatalf("精确唯一候选应优先，得到 %q", got)
	}
}

func TestBuildAudioIndexCollectsPlayableFiles(t *testing.T) {
	root := t.TempDir()
	writeRelocateFile(t, filepath.Join(root, "专辑A", "龙.flac"), "fLaC")
	writeRelocateFile(t, filepath.Join(root, "专辑B", "龙.flac"), "fLaC")
	writeRelocateFile(t, filepath.Join(root, "Song.MP3"), "ID3")
	writeRelocateFile(t, filepath.Join(root, "audiobook.m4b"), "M4B")
	writeRelocateFile(t, filepath.Join(root, "old.aac"), "AAC")
	writeRelocateFile(t, filepath.Join(root, "notes.txt"), "x")
	writeRelocateFile(t, filepath.Join(root, "cover.jpg"), "x")

	idx := NewRelocator().buildIndex([]string{"", filepath.Join(root, "不存在的目录"), root})
	cases := []struct {
		key  string
		want int
	}{
		{"龙.flac", 2}, {"song.mp3", 1}, {"audiobook.m4b", 1}, {"old.aac", 1},
		{"notes.txt", 0}, {"cover.jpg", 0},
	}
	for _, c := range cases {
		if got := len(idx[c.key]); got != c.want {
			t.Errorf("索引键 %q 应有 %d 条，实际 %d", c.key, c.want, got)
		}
	}
	for _, p := range idx["song.mp3"] {
		if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(root)) {
			t.Errorf("索引路径应在音乐目录下：%q", p)
		}
	}
}

func TestRelocateAudioPathByFileNameAndAlbumDir(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "专辑A")
	dirB := filepath.Join(root, "专辑B")
	writeRelocateFile(t, filepath.Join(dirA, "同名.flac"), "fLaC")
	writeRelocateFile(t, filepath.Join(dirB, "同名.flac"), "fLaC")
	unique := filepath.Join(dirA, "唯一.flac")
	writeRelocateFile(t, unique, "fLaC")
	traditional := filepath.Join(dirA, "龍的傳人.flac")
	writeRelocateFile(t, traditional, "fLaC")

	r := NewRelocator()
	dirs := []string{root}
	if got := r.Relocate("唯一.flac", "", dirs); got != unique {
		t.Errorf("唯一同名应直接命中：%q", got)
	}
	if got := r.Relocate("同名.flac", dirA, dirs); got != filepath.Join(dirA, "同名.flac") {
		t.Errorf("应按专辑目录选中 A：%q", got)
	}
	if got := r.Relocate("同名.flac", "", dirs); got != "" {
		t.Errorf("多份同名无法消歧应返回空：%q", got)
	}
	if got := r.Relocate("龙的传人.flac", "", dirs); got != traditional {
		t.Errorf("繁简归一应命中：%q", got)
	}
	if got := r.Relocate("", "", dirs); got != "" {
		t.Errorf("空文件名应返回空：%q", got)
	}
	if got := r.Relocate("唯一.flac", "", nil); got != "" {
		t.Errorf("没有音乐目录应返回空：%q", got)
	}
}

func TestRelocatorDropsIndexBuiltBeforeReset(t *testing.T) {
	r := NewRelocator()
	dirs := []string{"/music"}
	key, _ := relocateKey(dirs)
	r.mu.Lock()
	staleGen := r.gen
	r.mu.Unlock()

	// 模拟 buildIndex 进行期间调用了 Reset：构建完成时带的是旧 generation。
	r.Reset()
	r.storeBuilt(key, map[string][]string{
		"old.flac": {"/music/old.flac"},
	}, staleGen)
	if r.fresh(key) {
		t.Fatal("Reset 之前开始构建的索引不应在清空后写回缓存")
	}

	// 当前 generation 的构建结果正常缓存。
	r.mu.Lock()
	currentGen := r.gen
	r.mu.Unlock()
	r.storeBuilt(key, map[string][]string{
		"new.flac": {"/music/new.flac"},
	}, currentGen)
	if !r.fresh(key) {
		t.Fatal("当前 generation 的索引应正常写入缓存")
	}
}

func TestAudioIndexCacheUntilTTLOrDirChange(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "a.flac")
	writeRelocateFile(t, first, "fLaC")
	r := NewRelocator()
	dirs := []string{root}
	key, _ := relocateKey(dirs)
	r.ensure(dirs)
	if !r.fresh(key) {
		t.Fatal("建完索引后应判定为新鲜")
	}
	if got := r.Relocate("a.flac", "", dirs); got != first {
		t.Fatalf("建索引后应能定位：%q", got)
	}
	second := filepath.Join(root, "b.flac")
	writeRelocateFile(t, second, "fLaC")
	if got := r.Relocate("b.flac", "", dirs); got != "" {
		t.Fatalf("索引有效期内不该重新遍历：%q", got)
	}
	r.mu.Lock()
	e := r.indexes[key]
	e.at = time.Now().Add(-relocateIndexTTL - time.Second)
	r.indexes[key] = e
	r.mu.Unlock()
	if r.fresh(key) {
		t.Fatal("超过 TTL 后不该新鲜")
	}
	if got := r.Relocate("b.flac", "", dirs); got != second {
		t.Fatalf("重建后应定位新文件：%q", got)
	}
	// 不同目录集合各自缓存，不能把旧目录结果覆盖掉；切回旧目录应直接复用。
	other := t.TempDir()
	otherKey, _ := relocateKey([]string{other})
	r.ensure([]string{other})
	if !r.fresh(otherKey) {
		t.Fatal("新目录应有新索引")
	}
	if !r.fresh(key) {
		t.Fatal("旧目录的索引不应被另一目录集合覆盖")
	}
	third := filepath.Join(root, "c.flac")
	writeRelocateFile(t, third, "fLaC")
	if got := r.Relocate("c.flac", "", dirs); got != "" {
		t.Fatalf("切回旧目录应复用缓存而非重建：%q", got)
	}
	// 同一组目录换顺序/尾分隔符共享同一份缓存。
	combinedKey, _ := relocateKey([]string{root, other})
	r.ensure([]string{other, root + string(os.PathSeparator)})
	if !r.fresh(combinedKey) {
		t.Fatalf("顺序不同的同一目录集合应共享缓存：%q", combinedKey)
	}
	if got := r.Relocate("a.flac", "", []string{root + string(os.PathSeparator), other}); got != first {
		t.Fatalf("换序后仍应命中缓存定位：%q", got)
	}
}
