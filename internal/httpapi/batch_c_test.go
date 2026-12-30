package httpapi

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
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
