package organize

// ExecuteItem 是「真正把文件挪进库」的那一步，此前只覆盖了成功落位与两条失败。
// 冲突跳过、同文件拒绝、目标越界、覆盖备份、随行文件（歌词/封面）的四种
// 已有/缺失组合、以及导出的几个 0% 包装函数，都在这里钉住。

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 在 Windows 用无需权限的目录 junction，其它平台用软链；
// 两种方式对 Lstat/EvalSymlinks 的表现与库内软链专辑布局一致。
func symlinkDirOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("本机不能建目录 junction：%v\n%s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不能建目录软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func libItem(root string) Item {
	return Item{
		Src:     filepath.Join(root, "inbox", "01 - 测试.wav"),
		DstDir:  filepath.Join(root, "lib", "歌手", "专辑"),
		Dst:     filepath.Join(root, "lib", "歌手", "专辑", "01 - 测试.wav"),
		DstName: "01 - 测试.wav",
	}
}

// 规划阶段已判定冲突：直接跳过，备注 code 跟着冲突类型走，不再碰磁盘。
func TestExecuteItemConflictNotes(t *testing.T) {
	root := t.TempDir()
	for conflict, want := range map[string]string{
		"exists":  "按覆盖策略跳过",
		"dup":     "另有文件已占该目标",
		"unknown": "先补标签再整理",
		"weird":   "冲突，跳过",
	} {
		it := libItem(root)
		it.Conflict = conflict
		out := ExecuteItem(it, ExecOptions{})
		if out.Status != ExecSkipped {
			t.Fatalf("%s 应跳过：%s", conflict, out.Status)
		}
		if !strings.Contains(out.Note, want) {
			t.Fatalf("%s 备注不对：%s", conflict, out.Note)
		}
		if len(out.Notes) != 1 || out.Notes[0].Code != "organize_conflict_"+conflict {
			t.Fatalf("%s note code 不对：%#v", conflict, out.Notes)
		}
	}
}

// 规划判 replace 时，只有调用方显式 Overwrite=true 才替换；skip/dup 即使
// 传了 Overwrite 也必须拦住，不能把覆盖策略绕过。
func TestExecuteItemConflictReplaceHonorsOverwrite(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	if err := os.MkdirAll(filepath.Dir(it.Src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 4); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Dst, 1); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(it.Dst)

	replace := it
	replace.Conflict = "exists"
	replace.Verdict = "replace"
	out := ExecuteItem(replace, ExecOptions{})
	if out.Status != ExecSkipped {
		t.Fatalf("未传 Overwrite 时 replace 冲突仍应跳过：%s %#v", out.Status, out.Notes)
	}
	out = ExecuteItem(replace, ExecOptions{Overwrite: true})
	if out.Status != ExecPlaced {
		t.Fatalf("replace + Overwrite 应覆盖落位：%s %s", out.Status, out.Note)
	}
	after, _ := os.Stat(it.Dst)
	if after.Size() == before.Size() {
		t.Fatal("目标没有被新文件替换")
	}

	skip := libItem(t.TempDir())
	skip.Conflict = "exists"
	skip.Verdict = "skip_lower"
	out = ExecuteItem(skip, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped || out.Notes[0].Code != "organize_conflict_exists" {
		t.Fatalf("skip_lower 即使传 Overwrite 也应跳过：%s %#v", out.Status, out.Notes)
	}
	dup := libItem(t.TempDir())
	dup.Conflict = "dup"
	dup.Verdict = "replace"
	out = ExecuteItem(dup, ExecOptions{Overwrite: true})
	if out.Status != ExecSkipped || out.Notes[0].Code != "organize_conflict_dup" {
		t.Fatalf("dup 永不覆盖：%s %#v", out.Status, out.Notes)
	}
}

// 规划缺路径：直接失败，且不去 stat 空路径。
func TestExecuteItemMissingPaths(t *testing.T) {
	out := ExecuteItem(Item{Src: "x.wav", Dst: "", DstDir: ""}, ExecOptions{})
	if out.Status != ExecFailed || !strings.Contains(out.Note, "缺少源或目标路径") {
		t.Fatalf("缺路径应失败：%s %s", out.Status, out.Note)
	}
}

// 源不存在 / 源是目录：都跳过，但备注要能区分（一个让用户去找文件，一个说明规划错了）。
func TestExecuteItemBadSource(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	out := ExecuteItem(it, ExecOptions{})
	if out.Status != ExecSkipped || !strings.Contains(out.Note, "源文件已不存在") {
		t.Fatalf("源缺失应跳过：%s %s", out.Status, out.Note)
	}
	if out.Notes[0].Code != "organize_source_missing" {
		t.Fatalf("note code 不对：%#v", out.Notes[0])
	}

	it2 := libItem(root)
	if err := os.MkdirAll(it2.Src, 0o755); err != nil {
		t.Fatal(err)
	}
	out2 := ExecuteItem(it2, ExecOptions{})
	if out2.Status != ExecSkipped || !strings.Contains(out2.Note, "源路径是目录") {
		t.Fatalf("源是目录应跳过：%s %s", out2.Status, out2.Note)
	}
}

// 目标已存在：默认跳过绝不覆盖；硬链指向同一文件时即使要求覆盖也拒绝。
func TestExecuteItemTargetExistsAndSameFile(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	if err := os.MkdirAll(filepath.Dir(it.Src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(it.Dst, []byte("旧文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{})
	if out.Status != ExecSkipped || out.Notes[0].Code != "organize_target_exists" {
		t.Fatalf("目标已存在应跳过：%s %#v", out.Status, out.Notes)
	}

	// 覆盖：旧文件被替换，备份删除。
	out2 := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out2.Status != ExecPlaced {
		t.Fatalf("允许覆盖时应落位：%s %s", out2.Status, out2.Note)
	}
	st, _ := os.Stat(it.Dst)
	if st.Size() == int64(len("旧文件")) {
		t.Fatalf("目标没被替换：%d", st.Size())
	}
	ents, _ := os.ReadDir(it.DstDir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".mldbak") {
			t.Fatalf("提交成功后备份应删除：%s", e.Name())
		}
	}

	// 同一文件（硬链）：字符串不同但同一 inode → 拒绝。
	root2 := t.TempDir()
	it3 := libItem(root2)
	os.MkdirAll(filepath.Dir(it3.Src), 0o755)
	os.MkdirAll(it3.DstDir, 0o755)
	if err := makeWAV(it3.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(it3.Src, it3.Dst); err != nil {
		t.Skipf("本文件系统不支持硬链：%v", err)
	}
	out3 := ExecuteItem(it3, ExecOptions{Overwrite: true})
	if out3.Status != ExecFailed || out3.Notes[0].Code != "organize_same_file" {
		t.Fatalf("同文件应拒绝：%s %#v", out3.Status, out3.Notes)
	}
}

// 目标解析后跑出库根：即使字符串看着在库里（软链），也不落位。
func TestExecuteItemTargetOutsideRoot(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	os.MkdirAll(filepath.Dir(it.Src), 0o755)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	// 目标放在库根之外，但把库根设成 lib 子目录。
	out := ExecuteItem(it, ExecOptions{Root: filepath.Join(root, "lib", "别的歌手")})
	if out.Status != ExecFailed || out.Notes[0].Code != "organize_target_outside_root" {
		t.Fatalf("越界应拒绝：%s %#v", out.Status, out.Notes)
	}
}

// 受支持的库内软链专辑布局：专辑目录软链到另一卷，逻辑路径仍在库根内，
// 落位应放行；直接拼在库外的逻辑路径仍由上面的越界用例拒绝。
func TestExecuteItemAllowsSymlinkAlbumDestination(t *testing.T) {
	root := t.TempDir()
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷", "专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	libRoot := filepath.Join(root, "lib")
	albumLink := filepath.Join(libRoot, "歌手", "软链专辑")
	if err := os.MkdirAll(filepath.Dir(albumLink), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, outsideAlbum, albumLink)
	store.SetAllowedSymlinkTargetsForTest([]string{outsideAlbum})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })

	it := libItem(root)
	it.DstDir = albumLink
	it.Dst = filepath.Join(albumLink, "01 - 测试.wav")
	if err := os.MkdirAll(filepath.Dir(it.Src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{Root: libRoot})
	if out.Status != ExecPlaced {
		t.Fatalf("库内软链专辑目标应可落位：%s %s %#v", out.Status, out.Note, out.Notes)
	}
	if _, err := os.Stat(filepath.Join(outsideAlbum, "01 - 测试.wav")); err != nil {
		t.Fatalf("文件应落在软链指向的真实专辑目录：%v", err)
	}
}

// 目标父路径被普通文件占住（stat 子路径返回 ENOTDIR）：应明确按建目录失败
// 报告，不能被 Windows 上同时匹配 fs.ErrNotExist 的语义误判成目标不存在。
func TestExecuteItemParentPathIsFileReportsMkdirFailed(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	if err := os.MkdirAll(filepath.Dir(it.Src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(it.DstDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(it.DstDir), []byte("占位文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{Root: filepath.Join(root, "lib")})
	if out.Status != ExecFailed || len(out.Notes) == 0 || out.Notes[0].Code != "organize_mkdir_failed" {
		t.Fatalf("父路径被文件占住应按建目录失败报告：%s %#v", out.Status, out.Notes)
	}
}

// 随行文件：歌词跟歌走、封面跟专辑目录走。
// 四种组合分别断言：新复制、库里已有同名且内容一致（可删源）、内容不同（保源）、
// 封面已在（不覆盖）。
func TestExecuteItemSidecarCombinations(t *testing.T) {
	newRoot := func(t *testing.T) (Item, string) {
		root := t.TempDir()
		it := libItem(root)
		os.MkdirAll(filepath.Dir(it.Src), 0o755)
		if err := makeWAV(it.Src, 1); err != nil {
			t.Fatal(err)
		}
		return it, root
	}

	// 1) 歌词/封面都新复制：placed 两条，删源时歌词源一起删，封面源保留。
	it, _ := newRoot(t)
	lyric := filepath.Join(filepath.Dir(it.Src), "01 - 测试.lrc")
	cover := filepath.Join(filepath.Dir(it.Src), "cover.jpg")
	os.WriteFile(lyric, []byte("歌词"), 0o644)
	os.WriteFile(cover, []byte("封面"), 0o644)
	it.Lyric, it.Cover = lyric, cover
	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		t.Fatalf("应落位：%s %s", out.Status, out.Note)
	}
	if len(out.Sidecars) != 2 {
		t.Fatalf("歌词与封面都应落位：%v", out.Sidecars)
	}
	if _, err := os.Stat(lyric); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("歌词源应随音频删除：%v", err)
	}
	if _, err := os.Stat(cover); err != nil {
		t.Fatalf("封面源必须保留（整张专辑共用）：%v", err)
	}

	// 2) 库里已有同名歌词且内容一致：不覆盖但视为已到位，删源歌词。
	it2, _ := newRoot(t)
	lyricDst := filepath.Join(it2.DstDir, "01 - 测试.lrc")
	os.MkdirAll(it2.DstDir, 0o755)
	os.WriteFile(lyricDst, []byte("同一份"), 0o644)
	lyric2 := filepath.Join(filepath.Dir(it2.Src), "01 - 测试.lrc")
	os.WriteFile(lyric2, []byte("同一份"), 0o644)
	it2.Lyric = lyric2
	out2 := ExecuteItem(it2, ExecOptions{DeleteSource: true})
	codes := noteCodes(out2.Notes)
	if !containsStr(codes, "organize_lyric_same") {
		t.Fatalf("应记「内容一致」：%v", codes)
	}
	if _, err := os.Stat(lyric2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("内容一致时删源歌词才安全：%v", err)
	}

	// 3) 内容不同：保留库里版本，源歌词不删。
	it3, _ := newRoot(t)
	os.MkdirAll(it3.DstDir, 0o755)
	os.WriteFile(filepath.Join(it3.DstDir, "01 - 测试.lrc"), []byte("库里的"), 0o644)
	lyric3 := filepath.Join(filepath.Dir(it3.Src), "01 - 测试.lrc")
	os.WriteFile(lyric3, []byte("源里的"), 0o644)
	it3.Lyric = lyric3
	out3 := ExecuteItem(it3, ExecOptions{DeleteSource: true})
	if !containsStr(noteCodes(out3.Notes), "organize_lyric_differs") {
		t.Fatalf("应记「内容不同」：%v", noteCodes(out3.Notes))
	}
	if _, err := os.Stat(lyric3); err != nil {
		t.Fatalf("内容不同时源歌词不能删：%v", err)
	}

	// 4) 专辑目录已有封面：不覆盖，备注 organize_cover_exists。
	it4, _ := newRoot(t)
	os.MkdirAll(it4.DstDir, 0o755)
	os.WriteFile(filepath.Join(it4.DstDir, "cover.jpg"), []byte("库里的封面"), 0o644)
	cover4 := filepath.Join(filepath.Dir(it4.Src), "cover.jpg")
	os.WriteFile(cover4, []byte("源封面"), 0o644)
	it4.Cover = cover4
	out4 := ExecuteItem(it4, ExecOptions{})
	if !containsStr(noteCodes(out4.Notes), "organize_cover_exists") {
		t.Fatalf("应记「已有封面」：%v", noteCodes(out4.Notes))
	}

	// 5) 歌词源在规划后被删掉：落位仍成功，但记「源文件不存在」且不删源。
	it5, _ := newRoot(t)
	it5.Lyric = filepath.Join(filepath.Dir(it5.Src), "很久以前.lrc")
	out5 := ExecuteItem(it5, ExecOptions{})
	if out5.Status != ExecPlaced {
		t.Fatalf("歌词缺失不应改变落位结论：%s %s", out5.Status, out5.Note)
	}
	if !containsStr(noteCodes(out5.Notes), "organize_lyric_source_missing") {
		t.Fatalf("应记歌词源缺失：%v", noteCodes(out5.Notes))
	}
}

// 目标目录位置被一个同名文件占住时，MkdirAll 必须失败并说明，不能继续往下复制。
func TestExecuteItemMkdirFailsWhenDstDirIsFile(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	os.MkdirAll(filepath.Dir(it.Src), 0o755)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(it.DstDir), 0o755)
	if err := os.WriteFile(it.DstDir, []byte("我是文件不是目录"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{})
	if out.Status != ExecFailed || out.Notes[0].Code != "organize_mkdir_failed" {
		t.Fatalf("目标目录不可建应失败：%s %#v", out.Status, out.Notes)
	}
}

// 复制过去的字节对但读不出音频：必须拒绝落位（不能让坏文件进库）。
func TestExecuteItemRejectsUnreadableCopy(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	os.MkdirAll(filepath.Dir(it.Src), 0o755)
	if err := os.WriteFile(it.Src, []byte("这不是音频，只是同名 .wav 的文本"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ExecuteItem(it, ExecOptions{})
	if out.Status != ExecFailed || out.Notes[0].Code != "organize_copy_unreadable" {
		t.Fatalf("读不出音频应失败：%s %#v", out.Status, out.Notes)
	}
	if _, err := os.Stat(it.Dst); err == nil {
		t.Fatal("坏文件不能落成正式目标名")
	}
}

// 删源失败：已落位的事实保留，但要提示去看待整理目录的权限；源音频没删掉时
// 不能顺手把源歌词删掉，避免出现「音频还在、歌词没了」的半清理。
func TestExecuteItemDeleteSourceFails(t *testing.T) {
	root := t.TempDir()
	it := libItem(root)
	os.MkdirAll(filepath.Dir(it.Src), 0o755)
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	it.Lyric = filepath.Join(filepath.Dir(it.Src), "01.lrc")
	if err := os.WriteFile(it.Lyric, []byte("[00:01]hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Windows 上带只读属性的文件删不掉；Unix 上要目录不可写才会失败。
	if err := os.Chmod(it.Src, 0o444); err != nil {
		t.Skipf("本文件系统不支持只读属性：%v", err)
	}
	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		t.Fatalf("删源失败不影响落位结论：%s %s", out.Status, out.Note)
	}
	if !containsStr(noteCodes(out.Notes), "organize_delete_source_failed") {
		t.Skip("当前文件系统允许删除只读文件，跳过该分支")
	}
	if _, err := os.Stat(it.Src); err != nil {
		t.Fatalf("源文件应还在（删除失败）：%v", err)
	}
	if _, err := os.Stat(it.Lyric); err != nil {
		t.Fatalf("源音频删除失败时源歌词必须保留：%v", err)
	}
	if !containsStr(noteCodes(out.Notes), "organize_lyric_source_kept") {
		t.Fatalf("应备注源歌词保留：%#v", out.Notes)
	}
}

func noteCodes(n []NotePart) []string {
	out := make([]string, 0, len(n))
	for _, p := range n {
		out = append(out, p.Code)
	}
	return out
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// publishNoReplace：成功走硬链，目标已存在时返回 ErrExist 且不动已有文件。
func TestPublishNoReplace(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".part.lrc")
	os.WriteFile(part, []byte("歌词"), 0o644)
	dst := filepath.Join(dir, "01.lrc")
	if err := filetx.PublishNoReplace(part, dst); err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("目标不存在：%v", err)
	}
	if _, err := os.Stat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("成功后应移走中间文件：%v", err)
	}

	part2 := filepath.Join(dir, ".part2.lrc")
	os.WriteFile(part2, []byte("新歌词"), 0o644)
	if err := filetx.PublishNoReplace(part2, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("目标已存在应返回 ErrExist：%v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "歌词" {
		t.Fatalf("已有目标被改了：%s", b)
	}

	if err := filetx.PublishNoReplace(filepath.Join(dir, "缺.lrc"), filepath.Join(dir, "x.lrc")); err == nil {
		t.Fatal("中间文件不存在应报错")
	}
}

// srcReadError 要能透出原始错误（调用方靠 errors.Is 区分源/目标问题）。
func TestSrcReadErrorUnwrap(t *testing.T) {
	base := errors.New("底层错误")
	e := &srcReadError{err: base}
	if e.Error() != "底层错误" || !errors.Is(e, base) {
		t.Fatalf("包装不对：%v", e)
	}
}

// 导出的几个包装函数必须与内部实现一致（httpapi/jobs 都靠它们）。
func TestOrganizeWrappers(t *testing.T) {
	if NormArtistKey("周杰伦") != normArtistKey("周杰伦") {
		t.Fatal("NormArtistKey 与内部实现不一致")
	}
	if got, want := len(LibraryAlbumDirs()), len(libraryAlbumDirs()); got != want {
		t.Fatalf("LibraryAlbumDirs 与内部实现不一致：%d vs %d", got, want)
	}
	if got := ScanArtistRegions("", nil); got == nil {
		t.Fatal("ScanArtistRegions 空输入应返回空 map")
	}
	if got := seed.SeedAliasCandidates(); got == nil {
		t.Fatal("SeedAliasCandidates 应返回非 nil map")
	}
	// 返回的是副本：调用方改了不能污染内置名单。
	for k, v := range seed.SeedAliasCandidates() {
		if len(v) > 0 {
			v[0] = "污染"
			if again := seed.SeedAliasCandidates()[k]; len(again) > 0 && again[0] == "污染" {
				t.Fatalf("种子别名被外部改动污染了：%s", k)
			}
			break
		}
	}
	if len(Presets()) < 3 {
		t.Fatal("模板预设至少要有三个")
	}
	if RegionStamp() <= 0 {
		t.Fatal("RegionStamp 应返回正时间戳")
	}
}
