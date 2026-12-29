package httpapi

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestNormalizeSharedRootPreservesRoots(t *testing.T) {
	if got := normalizeSharedRoot("relative/path"); got != "" {
		t.Fatalf("相对路径应拒绝：%q", got)
	}
	if runtime.GOOS != "windows" {
		if got := normalizeSharedRoot("/"); got != "/" {
			t.Fatalf("Unix 根应保持 /：%q", got)
		}
		if got := normalizeSharedRoot("/music/library/"); got != "/music/library" {
			t.Fatalf("普通路径应去掉尾斜杠：%q", got)
		}
		if got := normalizeSharedRoot("/music/library///"); got != "/music/library" {
			t.Fatalf("多个尾斜杠应去掉：%q", got)
		}
		return
	}
	cases := map[string]string{
		`C:\`:                   "C:/",
		`C:/`:                   "C:/",
		`C:\Music\`:             "C:/Music",
		`C:/Music/`:             "C:/Music",
		`\\server\share\`:       "//server/share",
		`\\server\share\Music\`: "//server/share/Music",
	}
	for raw, want := range cases {
		if got := normalizeSharedRoot(raw); got != want {
			t.Fatalf("normalizeSharedRoot(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestTrackAudioSigUsesNanoseconds(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(f, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	want := strconv.FormatInt(st.Size(), 10) + "-" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	if got := trackAudioSig(model.Track{Path: f}); got != want {
		t.Fatalf("音频签名应为大小-纳秒 mtime：got=%q want=%q", got, want)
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

func TestOrganizeTagsRejectedWhileOrganizeRunning(t *testing.T) {
	m := jobs.NewManager()
	_ = m.NewJob("整理入库", "organize")
	s := NewServerWithManager(m)

	rec := httptest.NewRecorder()
	if err := s.organizeBusyError(); err == nil {
		t.Fatal("存在进行中的整理任务时应拒绝修改标签")
	} else {
		httpkit.WriteHandlerError(rec, err)
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "organize_busy") {
		t.Fatalf("应返回 409 organize_busy：code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 全自动整理（kind=auto）同样会搬 inbox 文件，改标签也必须被挡住。
	autoMgr := jobs.NewManager()
	_ = autoMgr.NewJob("全自动整理", "auto")
	autoSrv := NewServerWithManager(autoMgr)
	recAuto := httptest.NewRecorder()
	if err := autoSrv.organizeBusyError(); err == nil {
		t.Fatal("存在进行中的全自动整理任务时应拒绝修改标签")
	} else {
		httpkit.WriteHandlerError(recAuto, err)
	}
	if recAuto.Code != http.StatusConflict || !strings.Contains(recAuto.Body.String(), "organize_busy") {
		t.Fatalf("应返回 409 organize_busy：code=%d body=%s", recAuto.Code, recAuto.Body.String())
	}

	idle := NewServerWithManager(jobs.NewManager())
	if err := idle.organizeBusyError(); err != nil {
		t.Fatal("没有整理任务时不应拦截")
	}
}
