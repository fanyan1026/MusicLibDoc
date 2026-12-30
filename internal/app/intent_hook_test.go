package app

// 意图记账的接线测试：落位成功要收尾，落位不明要留一条可核对的记录。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizeOneSuccessSettlesIntent(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "\xff\xfb\x90\x64\x00\x00\x00\x00")
	dst := filepath.Join(root, "out", "a.mp3")

	res, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: dst, Config: cfg,
		CheckIntegrity: func(string) IngestIntegrityResult { return IngestIntegrityResult{OK: true} },
	})
	if fail != nil {
		t.Fatalf("入库失败：%+v", fail)
	}
	if res.Outcome.Status != organize.ExecPlaced {
		t.Fatalf("应落位：%+v", res.Outcome)
	}
	left, err := intent.Reconcile()
	if err != nil {
		t.Fatalf("核对意图失败：%v", err)
	}
	if len(left) != 0 {
		t.Fatalf("成功落位后不该留下未完成意图：%+v", left)
	}
	// 记账确实发生了：日志里能找到这次落位的 begin 与 done。
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "intent.jsonl"))
	if err != nil {
		t.Fatalf("读取意图日志失败：%v", err)
	}
	if !strings.Contains(string(b), `"kind":"organize"`) || !strings.Contains(string(b), `"stage":"done"`) {
		t.Fatalf("意图日志没记下这次落位：%s", b)
	}
}

func TestOrganizeOneUnknownRecordsFailureWithoutLeftover(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "\xff\xfb\x90\x64\x00\x00\x00\x00")
	dst := filepath.Join(root, "out", "a.mp3")

	oldExec := organizeOneExecute
	t.Cleanup(func() { organizeOneExecute = oldExec })
	organizeOneExecute = func(organize.Item, organize.ExecOptions) organize.Outcome {
		return organize.Outcome{Status: organize.ExecUnknown, TargetMayBeNew: true, Note: "提交时目标已存在，结果不明"}
	}

	if _, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: dst, Config: cfg,
		CheckIntegrity: func(string) IngestIntegrityResult { return IngestIntegrityResult{OK: true} },
	}); fail != nil {
		t.Fatalf("结果不明不应作为校验失败：%+v", fail)
	}

	left, err := intent.Reconcile()
	if err != nil {
		t.Fatalf("核对意图失败：%v", err)
	}
	// 结果不明已经随这次响应告知用户（并登记成待核对记录），启动核对不再重复告警。
	if len(left) != 0 {
		t.Fatalf("已告知的失败不该再当成崩溃遗留：%+v", left)
	}
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "intent.jsonl"))
	if err != nil {
		t.Fatalf("读取意图日志失败：%v", err)
	}
	if !strings.Contains(string(b), `"stage":"failed"`) || !strings.Contains(string(b), "结果不明") {
		t.Fatalf("意图日志应留下失败原因：%s", b)
	}
}

func TestRevertIntakeSettlesIntent(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root, inbox, cfg := organizeOneCfg(t)
	src := filepath.Join(inbox, "r.mp3")
	writeTestFile(t, src, "\xff\xfb\x90\x64\x00\x00\x00\x00")
	res, fail := New().Organize.ApplyOne(OrganizeOneCommand{Src: src, Dst: filepath.Join(root, "out", "r.mp3"), Config: cfg})
	if fail != nil {
		t.Fatalf("入库失败：%+v", fail)
	}
	// 撤销按配置里的 organize.root/inbox 判定允许范围，测试配置要写进去。
	conf := store.LoadConfig()
	conf["music_dirs"] = []interface{}{root}
	org, ok := conf["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", conf["organize"])
	}
	org["root"], org["inbox"] = root, inbox
	if err := store.SaveConfig(conf); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := led.FindByDst(res.Dst)
	if !ok {
		t.Fatalf("账本里找不到刚落的文件：%s", res.Dst)
	}
	if _, rfail := New().Intake.Revert(IntakeRevertCommand{ID: rec.ID}); rfail != nil {
		t.Fatalf("撤销失败：%+v", rfail)
	}

	left, err := intent.Reconcile()
	if err != nil {
		t.Fatalf("核对意图失败：%v", err)
	}
	if len(left) != 0 {
		t.Fatalf("撤销成功后不该留下未完成意图：%+v", left)
	}
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "intent.jsonl"))
	if err != nil {
		t.Fatalf("读取意图日志失败：%v", err)
	}
	if !strings.Contains(string(b), `"kind":"intake_revert"`) {
		t.Fatalf("撤销也应记账：%s", b)
	}
}
