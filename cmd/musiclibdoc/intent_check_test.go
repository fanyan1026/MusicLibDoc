package main

// 启动核对与入库账本对账：账本已有目标就收口，别把已完成的操作报成半截。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func intentCheckSetup(t *testing.T) (root string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	return dir
}

func TestLogUnfinishedIntentsSettlesWhenLedgerHasTarget(t *testing.T) {
	dir := intentCheckSetup(t)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "a.flac")
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst,
		Size: 8, Status: intake.StatusPlaced,
	}); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(intent.KindOrganize, filepath.Join(dir, "inbox", "a.flac"), dst); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("账本已有该目标，不该再当成未完成：%+v", left)
	}
	store.SyncLogs()
	logText := readLog(t)
	if !strings.Contains(logText, "其实已完成") {
		t.Fatalf("应在日志里说明这次其实已完成：%s", logText)
	}
}

func TestLogUnfinishedIntentsWarnsWhenLedgerLacksTarget(t *testing.T) {
	dir := intentCheckSetup(t)
	if _, err := intake.Default(); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "missing.flac")
	if _, err := j.Begin(intent.KindIntakeMove, filepath.Join(dir, "music", "old.flac"), dst); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Kind != intent.KindIntakeMove {
		t.Fatalf("账本里没有该目标时应保留待核对记录：%+v", left)
	}
	store.SyncLogs()
	logText := readLog(t)
	if !strings.Contains(logText, "上次有未完成的改路径") {
		t.Fatalf("应告警说明哪次没走完：%s", logText)
	}
}

func readLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(store.LogFile())
	if err != nil {
		t.Fatalf("读取日志失败：%v", err)
	}
	return string(b)
}
