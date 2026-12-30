package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// FILE 名对不上时，只有目录内恰有一个候选音频才允许回退（审计第六份 major 1）。
func TestFindCueAudioOnlyFallbackWhenUnique(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "CDImage.wav")
	b := filepath.Join(dir, "another.flac")
	os.WriteFile(a, []byte("x"), 0o644)
	if got := findCueAudio(dir, "CDImage.flac"); got != a {
		t.Fatalf("唯一候选时应回退到它: %v", got)
	}
	if err := os.WriteFile(b, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCueAudio(dir, "CDImage.flac"); got != "" {
		t.Fatalf("多个候选且 FILE 对不上时必须拒绝，实际: %v", got)
	}
	if got := findCueAudio(dir, "another.flac"); got != b {
		t.Fatalf("精确匹配不受影响: %v", got)
	}
	if got := findCueAudio(dir, "ANOTHER.FLAC"); got != b {
		t.Fatalf("大小写不敏感匹配: %v", got)
	}
	if got := findCueAudio(t.TempDir(), "x.flac"); got != "" {
		t.Fatal("空目录应返回空")
	}
}

// FILE 写成带目录的路径（CD1/track.flac、Windows 反斜杠）时也能对上（审计第七份 minor 3）。
func TestFindCueAudioMatchesBasename(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "track.wav")
	b := filepath.Join(dir, "other.flac")
	os.WriteFile(a, []byte("x"), 0o644)
	os.WriteFile(b, []byte("x"), 0o644)
	for _, want := range []string{"CD1/track.wav", `CD1\\track.wav`, "CD1/sub/track.wav"} {
		if got := findCueAudio(dir, want); got != a {
			t.Fatalf("%q 应按文件名匹配到 %v，实际 %v", want, a, got)
		}
	}
}

// CUE 候选列表不能把文件软链列成整轨来源：即使服务端路径校验已拒绝，
// 也不该在界面上诱导用户点选一个会跟随到库外的软链。
func TestCueAudioCandidatesSkipsFileSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.flac")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.flac")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.flac")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	got := cueAudioCandidates(dir)
	if len(got) != 1 || got[0] != "real.flac" {
		t.Fatalf("只应列出普通音频文件，不能包含文件软链：%v", got)
	}
}

func TestOneLineAndCueDetail(t *testing.T) {
	if got := oneLine("   "); got != "（空）" {
		t.Fatalf("空文案应显示（空），实际 %q", got)
	}
	long := strings.Repeat("字", 100)
	got := oneLine(long)
	if n := len([]rune(got)); n != 81 {
		t.Fatalf("超长应截到 80 + 省略号，实际 %d", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("截断应带省略号：%q", got)
	}
	if got := oneLine("  短  "); got != "短" {
		t.Fatalf("短文案应 trim，实际 %q", got)
	}

	obj := cueParseDetail(errors.New("CUE 第 3 行格式不对"))
	if obj == nil || core.Str(obj["detail"]) == "" {
		t.Fatalf("CUE 解析错误应包成带 detail 的对象，实际 %+v", obj)
	}
}

func TestCueLogicalPathMapsWalkRootItself(t *testing.T) {
	walkRoot := filepath.Join("/real", "music")
	logicalRoot := filepath.Join("/vol1", "music")
	if got := cueLogicalPath(walkRoot, walkRoot, logicalRoot); got != logicalRoot {
		t.Fatalf("根路径自身应映射回逻辑根：got=%q want=%q", got, logicalRoot)
	}
	child := filepath.Join(walkRoot, "album", "a.cue")
	want := filepath.Join(logicalRoot, "album", "a.cue")
	if got := cueLogicalPath(child, walkRoot, logicalRoot); got != want {
		t.Fatalf("子路径映射错误：got=%q want=%q", got, want)
	}
	sep := string(os.PathSeparator)
	if got := cueLogicalPath(walkRoot+sep, walkRoot+sep, logicalRoot+sep); got != logicalRoot {
		t.Fatalf("末尾斜杠根路径应归一为逻辑根：got=%q want=%q", got, logicalRoot)
	}
}

func TestCueWalkItemsReturnsWalkError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-exist")
	if _, err := cueWalkItems(missing, missing, "", nil); err == nil {
		t.Fatal("目录不可读时 cueWalkItems 必须返回错误，不能当空目录")
	}
}

func TestCueWalkErrActionKeepsRootErrorAndSkipsDescendants(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "bad")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(root)
	if err != nil || len(ents) == 0 {
		t.Fatalf("准备子目录失败：%v", err)
	}
	perm := fs.ErrPermission
	if got := cueWalkErrAction(root, root, nil, perm); !errors.Is(got, perm) {
		t.Fatalf("根目录失败必须返回原错误：%v", got)
	}
	if got := cueWalkErrAction(root, sub, ents[0], perm); got != fs.SkipDir {
		t.Fatalf("子目录失败应跳过子树，实际 %v", got)
	}
	file := filepath.Join(root, "a.cue")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cueWalkErrAction(root, file, nil, perm); got != nil {
		t.Fatalf("子文件失败应忽略，实际 %v", got)
	}
}
