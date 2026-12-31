package organize

// 随行文件（同名 .lrc / 专辑封面）单测：认文件、算目标、跟着落位、跟着撤回。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// 发布时目标已存在，提示必须说清「没覆盖、源文件还在」，不能说成目录不可写。
func TestSidecarCopyNoteExplainsLateTarget(tt *testing.T) {
	err := &os.LinkError{Op: "link", Old: "a", New: "b", Err: fs.ErrExist}
	note := sidecarCopyNote("cover", "封面没复制过去", err, "src.jpg", "dst.jpg")
	if !strings.Contains(note.Text, "未覆盖") || !strings.Contains(note.Text, "源文件保留") {
		tt.Fatalf("目标已存在时的提示不正确：%s", note.Text)
	}
	if note.Code != "organize_cover_target_appeared" {
		tt.Fatalf("目标已存在时的 code 不正确：%s", note.Code)
	}
	if strings.Contains(note.Text, "写") {
		tt.Fatalf("目标已存在不应被说成目录写入问题：%s", note.Text)
	}
}

// 同目录同名不同扩展的两首歌共用一份 .lrc：第一首落位并删源歌词后，第二首
// 不能再说「源歌词未删除」，而要说明源歌词已随其他曲目落位。
func TestExecuteSharedLyricSecondTrackDoesNotClaimSourceKept(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	src1 := filepath.Join(inbox, "01 - 测试.wav")
	src2 := filepath.Join(inbox, "01 - 测试.flac")
	lyric := filepath.Join(inbox, "01 - 测试.lrc")
	if err := makeWAV(src1, 1); err != nil {
		tt.Fatal(err)
	}
	minimalFLAC := append([]byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}, make([]byte, 34)...)
	if err := os.WriteFile(src2, minimalFLAC, 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(lyric, []byte("[00:01]同一份歌词\n"), 0o644); err != nil {
		tt.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	it1 := Item{Src: src1, Dst: filepath.Join(dstDir, "01 - 测试.wav"), DstDir: dstDir, DstName: "01 - 测试.wav", Lyric: lyric}
	if out := ExecuteItem(it1, ExecOptions{DeleteSource: true}); out.Status != ExecPlaced {
		tt.Fatalf("第一首应落位：%s %#v", out.Status, out.Notes)
	}
	if _, err := os.Stat(lyric); !errors.Is(err, os.ErrNotExist) {
		tt.Fatalf("第一首落位后源歌词应删除：%v", err)
	}
	it2 := Item{Src: src2, Dst: filepath.Join(dstDir, "01 - 测试.flac"), DstDir: dstDir, DstName: "01 - 测试.flac", Lyric: lyric}
	out2 := ExecuteItem(it2, ExecOptions{DeleteSource: true})
	if out2.Status != ExecPlaced {
		tt.Fatalf("第二首应落位：%s %#v", out2.Status, out2.Notes)
	}
	codes := noteCodes(out2.Notes)
	if !containsStr(codes, "organize_lyric_source_gone") {
		tt.Fatalf("应说明源歌词已不存在：%v %#v", codes, out2.Notes)
	}
	for _, n := range out2.Notes {
		if strings.Contains(n.Text, "源歌词未删除") {
			tt.Fatalf("源已不存在时不能提示源歌词未删除：%s", n.Text)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dstDir, "01 - 测试.lrc")); err != nil || !strings.Contains(string(b), "同一份歌词") {
		tt.Fatalf("库里歌词应保留：%v %q", err, b)
	}
}

func TestSidecarsFor(tt *testing.T) {
	dir := tt.TempDir()
	audio := filepath.Join(dir, "01 - 夜曲.flac")
	must := func(err error) {
		if err != nil {
			tt.Fatal(err)
		}
	}
	must(os.WriteFile(audio, []byte("x"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "01 - 夜曲.lrc"), []byte("[00:00]"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "folder.JPG"), []byte("img"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "cover.png"), []byte("img"), 0o644))
	// 这些不该被认成这首歌的随行文件
	must(os.WriteFile(filepath.Join(dir, "02 - 发如雪.lrc"), []byte("other"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "scan01.jpg"), []byte("scan"), 0o644))

	lyric, cover := SidecarsFor(audio)
	if filepath.Base(lyric) != "01 - 夜曲.lrc" {
		tt.Errorf("歌词应认同名 .lrc，得到 %q", lyric)
	}
	// 默认优先 cover.png（名字排前面），但 jpg 优先于 png：folder.JPG 应该赢
	if filepath.Base(cover) != "folder.JPG" {
		tt.Errorf("多张封面时应优先 jpg，得到 %q", cover)
	}
}

func TestSidecarsForNoSidecars(tt *testing.T) {
	dir := tt.TempDir()
	audio := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		tt.Fatal(err)
	}
	lyric, cover := SidecarsFor(audio)
	if lyric != "" || cover != "" {
		tt.Errorf("没有任何随行文件时应返回空，得到 %q / %q", lyric, cover)
	}
}

// 待整理目录里的软链歌词/封面不能被当成随行文件，否则整理会把库外内容复制进库。
func TestSidecarsForSkipsSymlinkedSidecars(tt *testing.T) {
	base := tt.TempDir()
	inbox := filepath.Join(base, "inbox")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		tt.Fatal(err)
	}
	audio := filepath.Join(inbox, "song.flac")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		tt.Fatal(err)
	}
	secretLrc := filepath.Join(outside, "secret.lrc")
	secretCover := filepath.Join(outside, "secret.jpg")
	for _, p := range []string{secretLrc, secretCover} {
		if err := os.WriteFile(p, []byte("secret"), 0o644); err != nil {
			tt.Fatal(err)
		}
	}
	if err := os.Symlink(secretLrc, filepath.Join(inbox, "song.lrc")); err != nil {
		tt.Skipf("当前系统不允许创建软链: %v", err)
	}
	if err := os.Symlink(secretCover, filepath.Join(inbox, "cover.jpg")); err != nil {
		tt.Skipf("当前系统不允许创建软链: %v", err)
	}
	// 软链 jpg 被跳过后，应退回同目录里真实的 png 封面。
	if err := os.WriteFile(filepath.Join(inbox, "cover.png"), []byte("img"), 0o644); err != nil {
		tt.Fatal(err)
	}

	lyric, cover := SidecarsFor(audio)
	if lyric != "" {
		tt.Fatalf("软链歌词不应被选中：%q", lyric)
	}
	if filepath.Base(cover) != "cover.png" {
		tt.Fatalf("软链封面不应被选中，应选真实 cover.png，实际 %q", cover)
	}
}

// 手动构造的 Item 直接带软链随行文件时，落位阶段也必须拒绝复制。
func TestExecuteRejectsSymlinkSidecar(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	secret := filepath.Join(tt.TempDir(), "secret.lrc")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	it.Src = filepath.Join(inbox, "01 - 测试.wav")
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(inbox, "01 - 测试.lrc")
	if err := os.Symlink(secret, it.Lyric); err != nil {
		tt.Skipf("当前系统不允许创建软链: %v", err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		tt.Fatalf("音频应照常落位：%s %s", out.Status, out.Note)
	}
	lyricDst := filepath.Join(it.DstDir, "01 - 测试.lrc")
	if _, err := os.Stat(lyricDst); !os.IsNotExist(err) {
		tt.Fatalf("软链歌词不应被复制进库：%v", err)
	}
	if _, err := os.Stat(secret); err != nil {
		tt.Fatalf("库外目标不应受影响：%v", err)
	}
	if out.Note == "" || !strings.Contains(out.Note, "不是普通文件") {
		tt.Fatalf("应给出源文件不是普通文件的说明，实际 %q", out.Note)
	}
}

func TestCopySidecarRejectsSymlinkSource(tt *testing.T) {
	dir := tt.TempDir()
	outside := filepath.Join(dir, "secret.lrc")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		tt.Fatal(err)
	}
	link := filepath.Join(dir, "song.lrc")
	if err := os.Symlink(outside, link); err != nil {
		tt.Skipf("当前系统不允许创建软链: %v", err)
	}
	dst := filepath.Join(dir, "out", "song.lrc")
	if err := copySidecar(link, dst); err == nil {
		tt.Fatal("copySidecar 不应复制软链源")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		tt.Fatalf("软链目标不应产生输出文件：%v", err)
	}
}

func TestSidecarTargetsFollowAudioName(tt *testing.T) {
	dst := filepath.Join("lib", "华语", "周杰伦", "2005 - 十一月的萧邦", "01 - 夜曲.flac")
	lyricDst, coverDst := SidecarTargets(dst, "inbox/01 - 夜曲.LRC", "inbox/folder.jpg")
	want := filepath.Join("lib", "华语", "周杰伦", "2005 - 十一月的萧邦", "01 - 夜曲.LRC")
	if lyricDst != want {
		tt.Errorf("歌词目标应跟音频同基名，得到 %q，期望 %q", lyricDst, want)
	}
	wantCover := filepath.Join("lib", "华语", "周杰伦", "2005 - 十一月的萧邦", "folder.jpg")
	if coverDst != wantCover {
		tt.Errorf("封面目标应落专辑目录，得到 %q，期望 %q", coverDst, wantCover)
	}
}

func TestExecuteCopiesSidecars(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	it.Src = filepath.Join(inbox, "01 - 测试.wav")
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(inbox, "01 - 测试.lrc")
	it.Cover = filepath.Join(inbox, "cover.jpg")
	if err := os.WriteFile(it.Lyric, []byte("[00:01]测试"), 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(it.Cover, []byte("jpeg"), 0o644); err != nil {
		tt.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		tt.Fatalf("落位失败：%s %s", out.Status, out.Note)
	}
	if len(out.Sidecars) != 2 {
		tt.Fatalf("应落位 2 个随行文件，得到 %v", out.Sidecars)
	}
	lyricDst := filepath.Join(it.DstDir, "01 - 测试.lrc")
	coverDst := filepath.Join(it.DstDir, "cover.jpg")
	for _, p := range []string{lyricDst, coverDst} {
		if _, err := os.Stat(p); err != nil {
			tt.Errorf("随行文件没落位：%s", p)
		}
	}
	// 删源：音频与歌词要清掉，封面留着（同专辑别的歌可能还要用）
	if _, err := os.Stat(it.Src); !os.IsNotExist(err) {
		tt.Error("源音频应已删除")
	}
	if _, err := os.Stat(it.Lyric); !os.IsNotExist(err) {
		tt.Error("已复制的源歌词应随音频一起删除")
	}
	if _, err := os.Stat(it.Cover); err != nil {
		tt.Error("封面源不该被删")
	}
}

func TestExecuteSidecarsDoNotOverwrite(tt *testing.T) {
	root := tt.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(root, "inbox", "01 - 测试.lrc")
	if err := os.WriteFile(it.Lyric, []byte("new"), 0o644); err != nil {
		tt.Fatal(err)
	}
	// 库里已经有同名歌词：不许覆盖
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	existing := filepath.Join(it.DstDir, "01 - 测试.lrc")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		tt.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: false})
	if out.Status != ExecPlaced {
		tt.Fatalf("音频应照常落位：%s", out.Status)
	}
	got, err := os.ReadFile(existing)
	if err != nil || string(got) != "old" {
		tt.Errorf("已有歌词被覆盖了：%q %v", got, err)
	}
	if len(out.Sidecars) != 0 {
		tt.Errorf("没复制成功的文件不该记进 Sidecars：%v", out.Sidecars)
	}
}

// 回归：库里已有同名歌词、但内容不同时，不能把它当成「歌词已落位」，
// 更不能删源歌词——那份可能是旧的或空占位，删了源就找不回来了。
func TestExecuteKeepsLyricSourceWhenExistingDiffers(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	it.Src = filepath.Join(inbox, "01 - 测试.wav")
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(inbox, "01 - 测试.lrc")
	if err := os.WriteFile(it.Lyric, []byte("[00:01]新歌词，内容和库里不同"), 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	existing := filepath.Join(it.DstDir, "01 - 测试.lrc")
	if err := os.WriteFile(existing, []byte("旧"), 0o644); err != nil {
		tt.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		tt.Fatalf("音频应照常落位：%s", out.Status)
	}
	if _, err := os.Stat(it.Lyric); err != nil {
		tt.Fatal("库里的同名歌词内容不同，源歌词不该被删")
	}
	if !strings.Contains(out.Note, "内容不同") {
		tt.Errorf("备注应说明源歌词被保留，实际 %q", out.Note)
	}
}

// 内容完全一致时才算「歌词已落位」，源歌词可以随音频一起清掉。
func TestExecuteDeletesLyricSourceWhenExistingSame(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	it.Src = filepath.Join(inbox, "01 - 测试.wav")
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(inbox, "01 - 测试.lrc")
	body := []byte("[00:01]同一份歌词")
	if err := os.WriteFile(it.Lyric, body, 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(it.DstDir, "01 - 测试.lrc"), body, 0o644); err != nil {
		tt.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		tt.Fatalf("音频应照常落位：%s", out.Status)
	}
	if _, err := os.Stat(it.Lyric); !os.IsNotExist(err) {
		tt.Fatal("库里已有内容一致的歌词，源歌词应随音频一起删除")
	}
}

func TestRevertSidecars(tt *testing.T) {
	root := tt.TempDir()
	srcDir := filepath.Join(root, "inbox")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	lyric := filepath.Join(root, "lib", "01 - 测试.lrc")
	if err := os.MkdirAll(filepath.Dir(lyric), 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(lyric, []byte("[00:01]"), 0o644); err != nil {
		tt.Fatal(err)
	}
	// 原目录已有同名文件：这一个留着，不许覆盖
	blocked := filepath.Join(root, "lib", "info.txt")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "info.txt"), []byte("old"), 0o644); err != nil {
		tt.Fatal(err)
	}

	moved, kept, shared, leftover := RevertSidecars([]string{lyric, blocked}, srcDir)
	if len(moved) != 1 || len(kept) != 1 || len(shared) != 0 || len(leftover) != 0 {
		tt.Fatalf("应退回 1 个、留 1 个、共用封面 0 个、源残留 0 个，得到 moved=%v kept=%v shared=%v leftover=%v", moved, kept, shared, leftover)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "01 - 测试.lrc")); err != nil {
		tt.Error("歌词应退回原目录")
	}
	if _, err := os.Stat(blocked); err != nil {
		tt.Error("目标已有同名时不该删掉库里的那个")
	}
}

// 账本里的随行文件路径不在允许目录内时必须拒绝搬动，避免被污染的记录把
// 库外文件搬进待整理目录。
func TestRevertSidecarsRejectsOutsideAllowedDirs(tt *testing.T) {
	root := tt.TempDir()
	srcDir := filepath.Join(root, "inbox")
	libRoot := filepath.Join(root, "lib")
	outside := filepath.Join(root, "outside.txt")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.MkdirAll(libRoot, 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		tt.Fatal(err)
	}
	moved, kept, shared, leftover := RevertSidecars([]string{outside}, srcDir, libRoot)
	if len(moved) != 0 || len(kept) != 1 || len(shared) != 0 || len(leftover) != 0 {
		tt.Fatalf("库外路径应拒绝移动并留在 kept，得到 moved=%v kept=%v shared=%v leftover=%v", moved, kept, shared, leftover)
	}
	if _, err := os.Stat(outside); err != nil {
		tt.Fatal("库外文件不应被移动")
	}
	if _, err := os.Stat(filepath.Join(srcDir, "outside.txt")); err == nil {
		tt.Fatal("库外文件不应出现在待整理目录")
	}
}

// 专辑共用封面不能被单条记录的撤销搬回待整理目录：搬走会让同专辑其它
// 仍在库里的曲目集体失去封面，而且没有副本。
func TestRevertKeepsAlbumCover(tt *testing.T) {
	root := tt.TempDir()
	srcDir := filepath.Join(root, "inbox")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		tt.Fatal(err)
	}
	cover := filepath.Join(root, "lib", "华语", "某专辑", "cover.jpg")
	if err := os.MkdirAll(filepath.Dir(cover), 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("jpeg"), 0o644); err != nil {
		tt.Fatal(err)
	}
	moved, kept, shared, leftover := RevertSidecars([]string{cover}, srcDir)
	if len(moved) != 0 || len(kept) != 0 || len(shared) != 1 || len(leftover) != 0 {
		tt.Fatalf("封面应归入 shared，得到 moved=%v kept=%v shared=%v leftover=%v", moved, kept, shared, leftover)
	}
	if _, err := os.Stat(cover); err != nil {
		tt.Error("封面应留在库里")
	}
	if _, err := os.Stat(filepath.Join(srcDir, "cover.jpg")); err == nil {
		tt.Error("封面不该被搬回待整理目录")
	}
}

// 复制小文件也不能先把固定 .mldpart 删掉：那是用户的文件时必须保留，
// 新实现改用随机隐藏中间态，复制成功后只清理本次创建的文件。
func TestCopySidecarKeepsExistingPartFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out", "cover.jpg")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	userPart := filepath.Join(dir, ".cover.jpg.mldpart")
	if err := os.WriteFile(userPart, []byte("用户文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := copySidecar(src, dst); err != nil {
		t.Fatalf("复制封面失败：%v", err)
	}
	if data, err := os.ReadFile(userPart); err != nil || string(data) != "用户文件" {
		t.Fatalf("固定 .mldpart 用户文件被删除/覆盖：%q err=%v", data, err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "new" {
		t.Fatalf("封面未复制成功：%q err=%v", data, err)
	}
}

// copySidecar 的 Stat 检查与发布之间仍有窗口：发布时必须用“不覆盖”语义，
// 不能在窗口内出现的用户同名文件上直接 Rename 覆盖。
func TestCopySidecarDoesNotOverwriteLateTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.jpg")
	dst := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	// dst 与 src 同路径，等价于“检查不存在后、发布前目标已经出现”。
	if err := copySidecar(src, dst); err == nil {
		t.Fatal("目标已存在时 copySidecar 应返回错误，不能覆盖")
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "new" {
		t.Fatalf("目标被破坏：%q err=%v", data, err)
	}
}

// 回归：封面复制成功不能让「歌词没落位」的源歌词被删。
// 旧实现的判据是 len(placed) > 0，封面成功即非空，源歌词被悄悄清掉。
func TestExecuteKeepsLyricSourceWhenLyricCopyFails(tt *testing.T) {
	root := tt.TempDir()
	inbox := filepath.Join(root, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		tt.Fatal(err)
	}
	it := testItem(root)
	it.Src = filepath.Join(inbox, "01 - 测试.wav")
	if err := makeWAV(it.Src, 1); err != nil {
		tt.Fatal(err)
	}
	it.Lyric = filepath.Join(inbox, "01 - 测试.lrc")
	it.Cover = filepath.Join(inbox, "cover.jpg")
	if err := os.WriteFile(it.Lyric, []byte("[00:01]测试"), 0o644); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(it.Cover, []byte("jpeg"), 0o644); err != nil {
		tt.Fatal(err)
	}
	// 让歌词复制必然失败：把源歌词路径做成目录，copyFileWithMode 会在
	// 打开后识别出不是普通文件并报 srcReadError，避免中间态文件名碰撞。
	if err := os.Remove(it.Lyric); err != nil {
		tt.Fatal(err)
	}
	if err := os.MkdirAll(it.Lyric, 0o755); err != nil {
		tt.Fatal(err)
	}

	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		tt.Fatalf("音频本身应落位成功：%s %s", out.Status, out.Note)
	}
	tt.Helper()
	if _, err := os.Stat(it.Cover); err != nil {
		tt.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(it.DstDir, "cover.jpg")); err != nil {
		tt.Fatalf("封面应复制成功，用于验证“封面成功”这一前提：%v", err)
	}
	if _, err := os.Stat(it.Lyric); err != nil {
		tt.Fatalf("歌词没复制成功时不能删源歌词，否则内容彻底丢失：%v", err)
	}
}

// 跨设备移动「目标已发布但删源失败」：目标已在原目录，算退回成功；
// 但库里还残留源文件，必须放进 leftover 单独提示，不能混进 kept 说成「已有同名文件」。
func TestRevertSidecarsReportsPublishedButSourceKept(tt *testing.T) {
	root := tt.TempDir()
	srcDir := filepath.Join(root, "inbox")
	sc := filepath.Join(root, "lib", "01 - 测试.lrc")
	if err := os.MkdirAll(filepath.Dir(sc), 0o755); err != nil {
		tt.Fatal(err)
	}
	if err := os.WriteFile(sc, []byte("[00:01]"), 0o644); err != nil {
		tt.Fatal(err)
	}
	old := moveSidecar
	moveSidecar = func(src, dst string) error {
		if err := os.WriteFile(dst, []byte("[00:01]"), 0o644); err != nil {
			return err
		}
		return storage.ErrSourceKept
	}
	tt.Cleanup(func() { moveSidecar = old })

	moved, kept, shared, leftover := RevertSidecars([]string{sc}, srcDir)
	if len(moved) != 1 || len(kept) != 0 || len(shared) != 0 || len(leftover) != 1 || leftover[0] != sc {
		tt.Fatalf("已发布但源残留应计入 moved+leftover，得到 moved=%v kept=%v shared=%v leftover=%v", moved, kept, shared, leftover)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "01 - 测试.lrc")); err != nil {
		tt.Fatal("原目录应已有退回的副本")
	}
	if _, err := os.Stat(sc); err != nil {
		tt.Fatal("本用例未真删源，库里源文件应保留")
	}
}
