package jobs

// 自动入库轮询（runAutoIngestOnce / StartAutoIngest）过去是 0%：它由 60 秒定时器
// 驱动，只有长时间运行的实例才会碰到。但这段逻辑直接决定「下载完的文件会不会
// 被搬进乐库」，一旦守卫失效就是把半截文件写进正式库、或者绕过扫描槽位跟扫描
// 抢磁盘。这里逐个断言它的四条前置守卫。

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func setOrganize(t *testing.T, org map[string]any) {
	t.Helper()
	cfg := store.LoadConfig()
	cfg["organize"] = org
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestRunAutoIngestOnceGuards(t *testing.T) {
	dir := t.TempDir()
	setupAutoScrapeEnv(t)
	resetSlotFlags()
	t.Cleanup(resetSlotFlags)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	waitDirCheckIdleForTest(t)

	// 1) 开关关着：什么都不做，也不占扫描槽位
	setOrganize(t, map[string]any{"auto_ingest": false})
	runAutoIngestOnce()
	if ScanSlotHeld() {
		t.Fatal("自动入库关闭时不该占扫描槽位")
	}

	// 2) 扫描槽位被别人占着：本轮跳过，且不能把别人的槽位清掉
	setOrganize(t, map[string]any{"auto_ingest": true})
	holder := occupyScanSlotForTest(t, "other")
	runAutoIngestOnce()
	if !ScanSlotHeld() {
		t.Fatal("抢不到槽位时不能释放别人的扫描标记")
	}
	ReleaseScanSlot("other", holder)

	// 3) 开了自动入库但没配「待整理」目录：读不到清单就退出，且必须释放槽位
	runAutoIngestOnce()
	if ScanSlotHeld() {
		t.Fatal("每轮结束必须释放扫描槽位，否则扫描永远起不来")
	}
}

func TestRunAutoIngestOnceStopsWhenFFmpegMissing(t *testing.T) {
	dir := t.TempDir()
	setupAutoScrapeEnv(t)
	resetSlotFlags()
	t.Cleanup(resetSlotFlags)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	waitDirCheckIdleForTest(t)

	inbox := filepath.Join(dir, "inbox")
	root := filepath.Join(dir, "lib")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(inbox, "Artist", "Album", "01 Track.mp3")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("not really an mp3"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 完整性校验开着但 ffmpeg 路径是错的：宁可原地等配置，也不能把可能只写了
	// 一半的文件搬进乐库（这是自动入库最重要的一条安全边界）。
	setOrganize(t, map[string]any{
		"auto_ingest":       true,
		"inbox":             inbox,
		"root":              root,
		"ffmpeg_path":       filepath.Join(dir, "no-such-ffmpeg.exe"),
		"verify_integrity":  true,
		"auto_ingest_delay": 0,
	})
	runAutoIngestOnce()

	if _, err := os.Stat(src); err != nil {
		t.Fatalf("ffmpeg 缺失时源文件必须留在待整理目录：%v", err)
	}
	ents, err := os.ReadDir(filepath.Join(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Fatalf("ffmpeg 缺失时不该往乐库里写任何东西，实际 %d 项", len(ents))
	}
	if ScanSlotHeld() {
		t.Fatal("这一轮结束后必须释放扫描槽位")
	}
}

func TestStartAutoIngestIsIdempotent(t *testing.T) {
	setupAutoScrapeEnv(t)
	resetSlotFlags()
	t.Cleanup(resetSlotFlags)
	t.Cleanup(func() {
		waitBackgroundDone(context.Background(), beginStopAutoIngest())
	})
	setOrganize(t, map[string]any{"auto_ingest": false})
	// 连调两次只应保持一个轮询协程；这里只验证不 panic、不重复占槽。
	Default.StartAutoIngest()
	Default.StartAutoIngest()
	if ScanSlotHeld() {
		t.Fatal("启动轮询不该立刻占住扫描槽位（第一拍在 60 秒后）")
	}
}
