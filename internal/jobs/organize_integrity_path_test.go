package jobs

// 整理任务「目录都合法但没有可整理文件」的收尾，以及入库完整性校验里
// 不依赖 ffmpeg 的判定逻辑（时间解析、容差、原因归类）。
//
// 这两块出错的表现都很隐蔽：前者会让扫描槽位一直被占，后者会把截断文件当成
// 完整文件入库、或者把好文件判成损坏。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 待整理目录为空时：任务要正常 done、汇总 total=0、并释放扫描槽位，
// 否则用户再点扫描会一直 409。
func TestStartOrganizeEmptyInbox(t *testing.T) {
	newTestManager(t)
	root := t.TempDir()
	inbox := t.TempDir()
	if err := store.UpdateConfig(func(cfg core.Obj) error {
		cfg["organize"] = core.Obj{"root": root, "inbox": inbox}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}

	// 带 override：走「配置嵌套合并」分支，且不能污染全局配置里的 organize。
	j := startQueuedSync(t, func() *Job {
		return StartOrganize(false, "整理", core.Obj{"delete_source": true})
	})
	if j.GetStatus() != "done" {
		t.Fatalf("空目录应正常结束，实际 %q：%v", j.GetStatus(), j.Logs)
	}
	if core.NumOr(j.Summary["total"], -1) != 0 {
		t.Fatalf("空目录 total 应为 0：%#v", j.Summary)
	}
	if !containsStr(j.Message, "没有音频文件") {
		t.Fatalf("应提示没有音频文件，实际 %q", j.Message)
	}
}

// ffmpeg -progress 的输出解析：优先 out_time，其次 out_time_us，都不认识时
// 必须报「拿不到时长」，不能把 0 当成真实时长。
func TestProgressDurationParsing(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want float64
		ok   bool
	}{
		{"out_time", "frame=1\nout_time=01:02:03.500000\n", 3723.5, true},
		{"超过两位小时", "out_time=100:00:00.250000\n", 360000.25, true},
		{"out_time_us", "out_time_us=1500000\n", 1.5, true},
		{"out_time 优先", "out_time=00:00:02.000000\nout_time_us=9000000\n", 2, true},
		{"out_time_ms 不可信", "out_time_ms=9000000\n", 0, false},
		{"空输出", "", 0, false},
	}
	for _, c := range cases {
		got, ok := progressDuration([]byte(c.out))
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%s: progressDuration=(%v,%v)，应为 (%v,%v)", c.name, got, ok, c.want, c.ok)
		}
	}

	// 非法时间值要拒绝，避免把负数/格式错误当成时长。
	for _, raw := range []string{"", "01:02", "aa:bb:cc", "01:-02:03", "01:02:-03"} {
		if _, ok := parseFFmpegTime(raw); ok {
			t.Errorf("parseFFmpegTime(%q) 应失败", raw)
		}
	}
	if got, ok := parseFFmpegTime(" 00:01:02.5 "); !ok || got != 62.5 {
		t.Fatalf("parseFFmpegTime 应去空白并解析小数秒，实际 %v %v", got, ok)
	}

	var c byteCounter
	if n, _ := c.Write([]byte("abc")); n != 3 || c != 3 {
		t.Fatalf("byteCounter 应累加字节数：%d %d", n, c)
	}
}

// 时长容差：短文件至少 0.25 秒，长文件按 0.2%，上限 1 秒。
// 容差太严会把编码器正常的多余帧判成截断。
func TestIntegrityTolerance(t *testing.T) {
	cases := map[float64]float64{
		1:      0.25,
		100:    0.25,
		500:    1,
		1000:   1,
		100000: 1,
	}
	for in, want := range cases {
		if got := integrityTolerance(in); got != want {
			t.Errorf("integrityTolerance(%v)=%v，应为 %v", in, got, want)
		}
	}
}

// 原因归类：文件头阶段给不出可用时长时，Code 为空要落到
// integrity_no_declared_duration，前端才有稳定文案。
func TestIssueFromExpected(t *testing.T) {
	issue := issueFromExpected(expectedDuration{Reason: "文件头没有时长"})
	if issue.Code != "integrity_no_declared_duration" || issue.Text != "文件头没有时长" {
		t.Fatalf("默认原因码不符：%#v", issue)
	}
	issue = issueFromExpected(expectedDuration{Code: "integrity_ogg_no_eos", Reason: "缺 EOS"})
	if issue.Code != "integrity_ogg_no_eos" {
		t.Fatalf("应保留原始原因码：%#v", issue)
	}

	// Payload 把 detail/detail_code/参数拼成接口可用的结构。
	p := IngestIntegrityIssue{
		Code:   "integrity_duration_mismatch",
		Params: core.Obj{"declared": "10.000", "actual": "3.000"},
		Text:   "只解码到 3 秒",
	}.Payload()
	if core.Str(p["detail"]) != "只解码到 3 秒" || core.Str(p["detail_code"]) != "integrity_duration_mismatch" {
		t.Fatalf("Payload 字段不符：%#v", p)
	}
	if core.Str(p["declared"]) != "10.000" || core.Str(p["actual"]) != "3.000" {
		t.Fatalf("Payload 应带原始参数：%#v", p)
	}
	if _, has := (IngestIntegrityIssue{Text: "x"}).Payload()["detail_code"]; has {
		t.Fatal("没有 Code 时不应写 detail_code")
	}
}

// 完整性校验开关：默认开启；显式 false 时直接放行，不碰 ffmpeg。
func TestIntegrityEnabledAndIngestGate(t *testing.T) {
	if !integrityEnabled(core.Obj{}) {
		t.Fatal("默认应开启完整性校验")
	}
	if integrityEnabled(core.Obj{"verify_integrity": false}) {
		t.Fatal("显式关闭后应返回 false")
	}
	ok, issue, warn := CheckIntegrityForIngestDetail(core.Obj{"verify_integrity": false}, "x.flac")
	if !ok || warn != nil || issue.Code != "" {
		t.Fatalf("关闭校验应直接放行：%v %#v %#v", ok, issue, warn)
	}
	if ok, msg, code := CheckIntegrityForIngest(core.Obj{"verify_integrity": false}, "x.flac"); !ok || msg != "" || code != "" {
		t.Fatalf("CheckIntegrityForIngest 关闭时也应放行：%v %q %q", ok, msg, code)
	}
	if ok, msg := VerifyIntegrityForIngest(core.Obj{"verify_integrity": false}, "x.flac"); !ok || msg != "" {
		t.Fatalf("VerifyIntegrityForIngest 关闭时也应放行：%v %q", ok, msg)
	}

	// 开启校验但 ffmpeg 不存在：按「无法判定」给出警告并继续入库，
	// 不能因为缺工具把用户拦住（这是配置问题，不是文件问题）。
	missing := filepath.Join(t.TempDir(), "no-such-ffmpeg")
	ok, issue, warn = CheckIntegrityForIngestDetail(core.Obj{"ffmpeg_path": missing}, "x.flac")
	if !ok || issue.Code != "" {
		t.Fatalf("缺 ffmpeg 时应放行：%v %#v", ok, issue)
	}
	if warn == nil || warn.Code != "integrity_ffmpeg_missing" {
		t.Fatalf("应给出 integrity_ffmpeg_missing 警告：%#v", warn)
	}
	if core.Str(warn.Params["detail"]) == "" {
		t.Fatal("警告应带原因明细")
	}

	// 非音频/损坏文件在「头声明时长」阶段就会失败，归类为 Bad + 读取失败。
	bad := filepath.Join(t.TempDir(), "broken.flac")
	if err := os.WriteFile(bad, []byte("not a flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	exp := declaredDuration(bad)
	if !exp.Bad || exp.Code != "integrity_read_header_failed" {
		t.Fatalf("损坏文件头应判为 Bad：%#v", exp)
	}
	if fileBase(bad) != "broken.flac" {
		t.Fatalf("fileBase=%q", fileBase(bad))
	}
	sig := integritySigOf(10, 20)
	if sig.Size != 10 || sig.MTime != 20 {
		t.Fatalf("指纹不符：%#v", sig)
	}
}
