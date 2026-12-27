package intent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newJournal(t *testing.T) *Journal {
	t.Helper()
	j, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return j
}

func TestBeginThenDoneLeavesNothingUnfinished(t *testing.T) {
	j := newJournal(t)
	e, err := j.Begin(KindOrganize, "/inbox/a.flac", "/music/a.flac")
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if e.ID == "" {
		t.Fatal("Begin 应返回带 ID 的条目")
	}
	if err := j.Mark(e, StageDone, ""); err != nil {
		t.Fatalf("Mark: %v", err)
	}
	un, err := j.Unfinished()
	if err != nil {
		t.Fatalf("Unfinished: %v", err)
	}
	if len(un) != 0 {
		t.Fatalf("收尾后不该有未完成条目：%+v", un)
	}
}

func TestUnfinishedKeepsBeginOnlyEntry(t *testing.T) {
	j := newJournal(t)
	if _, err := j.Begin(KindIntakeMove, "/music/a.flac", "/music/b.flac"); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	un, err := j.Unfinished()
	if err != nil {
		t.Fatalf("Unfinished: %v", err)
	}
	if len(un) != 1 {
		t.Fatalf("应有一条未完成条目，实际 %d", len(un))
	}
	if un[0].Stage != StageBegin || un[0].Kind != KindIntakeMove {
		t.Fatalf("条目内容不对：%+v", un[0])
	}
	if un[0].Src != "/music/a.flac" || un[0].Dst != "/music/b.flac" {
		t.Fatalf("源/目标路径没记住：%+v", un[0])
	}
}

func TestReconcileReportsDstExistenceAndStaysReadOnly(t *testing.T) {
	j := newJournal(t)
	dir := t.TempDir()
	landed := filepath.Join(dir, "landed.flac")
	if err := os.WriteFile(landed, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(KindOrganize, filepath.Join(dir, "src.flac"), landed); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(KindOrganize, filepath.Join(dir, "src2.flac"), filepath.Join(dir, "missing.flac")); err != nil {
		t.Fatal(err)
	}

	left, err := j.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(left) != 2 {
		t.Fatalf("应核对出 2 条，实际 %d", len(left))
	}
	// 最近的在前：第二条是目标不存在的那个。
	if left[0].DstExists || !left[1].DstExists {
		t.Fatalf("目标存在性判定不对：%+v", left)
	}
	// 只读：核对不会改动文件也不会写库。
	if _, err := os.Stat(landed); err != nil {
		t.Fatalf("核对不该动目标文件：%v", err)
	}
}

func TestMarkRejectsUnknownStage(t *testing.T) {
	j := newJournal(t)
	e, err := j.Begin(KindOrganize, "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Mark(e, StageBegin, ""); err == nil {
		t.Fatal("收尾阶段只允许 done/failed")
	}
	if err := j.Mark(nil, StageDone, ""); err != nil {
		t.Fatalf("nil 条目应静默忽略：%v", err)
	}
}

func TestBadLineIsSkippedNotFatal(t *testing.T) {
	dir := t.TempDir()
	j, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(KindOrganize, "a", "b"); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, fileName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{坏行}\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	un, err := j.Unfinished()
	if err != nil {
		t.Fatalf("坏行不该让核对整体失败：%v", err)
	}
	if len(un) != 1 {
		t.Fatalf("应保留正常条目，实际 %d", len(un))
	}
}

func TestCompactKeepsPendingAndRecentFinished(t *testing.T) {
	j := newJournal(t)
	pending, err := j.Begin(KindOrganize, "keep-src", "keep-dst")
	if err != nil {
		t.Fatal(err)
	}
	_ = pending
	for i := 0; i < maxKeepFinished+20; i++ {
		e, err := j.Begin(KindOrganize, "s", "d")
		if err != nil {
			t.Fatal(err)
		}
		if err := j.Mark(e, StageDone, ""); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(before), "\n"); got <= maxKeepFinished {
		t.Fatalf("测试前提不成立：写入 %d 行", got)
	}

	if err := j.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	un, err := j.Unfinished()
	if err != nil {
		t.Fatal(err)
	}
	if len(un) != 1 || un[0].ID != pending.ID {
		t.Fatalf("未收尾条目必须保留：%+v", un)
	}
	after, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Count(string(after), "\n")
	// 未收尾 1 条 begin + 最近 maxKeepFinished 条收尾记录。
	if lines != maxKeepFinished+1 {
		t.Fatalf("收敛后应是 %d 行，实际 %d", maxKeepFinished+1, lines)
	}
}

func TestCompactNoopWhenSmall(t *testing.T) {
	j := newJournal(t)
	e, err := j.Begin(KindOrganize, "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Mark(e, StageFailed, "结果不明"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	after, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("小文件收敛不该改写内容")
	}
}

func TestOpenRejectsEmptyDir(t *testing.T) {
	if _, err := Open("  "); err == nil {
		t.Fatal("空目录应当报错")
	}
}

func TestStaleBeginIsNotReportedAndGetsCompacted(t *testing.T) {
	j := newJournal(t)
	old := Entry{
		ID: "stale", Kind: KindOrganize, At: time.Now().Add(-staleAfter - time.Hour).Unix(),
		Src: "a", Dst: "b", Stage: StageBegin,
	}
	line, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.Path(), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	left, err := j.Reconcile()
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("超过 30 天的半截记录不该再核对：%+v", left)
	}
	if err := j.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	b, err := os.ReadFile(j.Path())
	if err != nil {
		t.Fatalf("Compact 后日志应存在：%v", err)
	}
	if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("过期的未收尾记录应被收敛掉：%s", b)
	}
}
