package trackstate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestDropLyricIssuesKeepsInstrumentalByFlag(t *testing.T) {
	tr := &model.Track{ID: "t1"}
	tr.Issues = []model.Issue{
		{Code: "lyric_missing", Level: "medium", Detail: "缺少歌词"},
		{Code: "lyric_too_large", Level: "high", Detail: "歌词文件过大"},
		{Code: "instrumental", Level: "info", Detail: "纯音乐"},
		{Code: "tag_missing", Level: "medium", Detail: "标签缺失"},
	}
	DropLyricIssues(tr, true)
	if len(tr.Issues) != 2 || tr.Issues[0].Code != "instrumental" || tr.Issues[1].Code != "tag_missing" {
		t.Fatalf("保留纯音乐时问题列表异常: %+v", tr.Issues)
	}
	DropLyricIssues(tr, false)
	if len(tr.Issues) != 1 || tr.Issues[0].Code != "tag_missing" {
		t.Fatalf("不保留纯音乐时问题列表异常: %+v", tr.Issues)
	}
}

func TestSetIssuesEmptyRecomputesStatus(t *testing.T) {
	tr := &model.Track{ID: "t1"}
	tr.Issues = []model.Issue{{Code: "lyric_missing", Level: "medium"}}
	SetIssuesEmpty(tr)
	if tr.Issues == nil || len(tr.Issues) != 0 || tr.IssueCount != 0 {
		t.Fatalf("清空问题列表后不应残留问题: issues=%v count=%d", tr.Issues, tr.IssueCount)
	}
	SetIssuesEmpty(nil)
}

func TestApplyManualValidAndStaleNotBilingual(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.lrc")
	if err := os.WriteFile(path, []byte("[00:00.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig := manualFileSig(path)
	if sig == "" {
		t.Fatal("测试歌词指纹不应为空")
	}
	tr := &model.Track{ID: "t1", LrcPath: path}
	manual := &model.Manual{NotBilingual: true, NotBilingualSig: sig}
	ApplyManual(tr, manual, nil)
	if !tr.NotBilingual || tr.NotBilingualNote != "" {
		t.Fatalf("有效指纹应保留非双语标记: flag=%v note=%q", tr.NotBilingual, tr.NotBilingualNote)
	}
	if err := os.WriteFile(path, []byte("[00:00.00]changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ApplyManual(tr, manual, nil)
	if tr.NotBilingual || tr.NotBilingualNote == "" || tr.ManualState.Flag("notbilingual") {
		t.Fatalf("歌词变更后标记应失效: flag=%v note=%q state=%+v", tr.NotBilingual, tr.NotBilingualNote, tr.ManualState)
	}
}

func TestApplyVerdictRulesAndSignatureGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.lrc")
	if err := os.WriteFile(path, []byte("[00:00.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig := manualFileSig(path)
	tr := &model.Track{ID: "t1", LrcPath: path}
	tr.Verify = model.NewTrackVerify("wrong", 0.55, "netease", "内容不一致", 1, "1.8.38", sig)
	if !ApplyVerdict(tr, "1.8.38") {
		t.Fatal("规则与指纹一致时应挂回 lrc_wrong")
	}
	found := false
	for _, is := range tr.Issues {
		if is.Code == "lrc_wrong" && is.Level == "high" {
			found = true
		}
	}
	if !found {
		t.Fatalf("未挂回 lrc_wrong: %+v", tr.Issues)
	}
	if ApplyVerdict(tr, "1.8.39") {
		t.Fatal("规则版本变化时结论应失效")
	}
	tr.Verify.Sig = "stale"
	if ApplyVerdict(tr, "1.8.38") {
		t.Fatal("签名变化时结论应失效")
	}
}

func TestApplyCompareAxisDoubt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.lrc")
	if err := os.WriteFile(path, []byte("[00:00.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := &model.Track{ID: "t1", LrcPath: path}
	tr.Compare = &model.TrackCompare{Verdict: "doubt", Sig: manualFileSig(path), Cov: 0.5, Source: "qq", At: 1}
	if !ApplyCompare(tr, "1.8.38") {
		t.Fatal("指纹一致时应挂回时间轴存疑")
	}
	if len(tr.Issues) != 1 || tr.Issues[0].Code != "lrc_axis_doubt" {
		t.Fatalf("问题列表异常: %+v", tr.Issues)
	}
	tr.Compare.Sig = "stale"
	if ApplyCompare(tr, "1.8.38") {
		t.Fatal("签名变化时比对结论应失效")
	}
}
