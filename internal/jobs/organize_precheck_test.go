package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Default.StartOrganize(deleteSource=true) 会逐项删除源文件，启动前必须确认待整理目录可写；
// 旧实现固定只检查可读，于是在只读 inbox 上会「预检通过 → 规划成功 → 逐项报无法删除源文件」。
// 这里断言它必须在搬动任何文件之前中止，并给出指向待整理目录的提示。
func TestStartOrganizeChecksInboxWritableWhenDeletingSource(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	inbox := t.TempDir()
	root := t.TempDir()
	src := filepath.Join(inbox, "track.flac")
	if err := os.WriteFile(src, []byte("fake-audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(inbox, 0o555); err != nil {
		t.Skipf("无法修改目录权限：%v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(inbox, 0o755) })
	// Windows、root 身份、btrfs trimacl 等环境不按 POSIX 位拒绝写入：探测一次，
	// 仍能建文件就跳过，否则这条用例会「通过」得毫无意义。
	if probe, err := os.CreateTemp(inbox, "probe-*"); err == nil {
		name := probe.Name()
		_ = probe.Close()
		_ = os.Remove(name)
		t.Skip("当前身份或文件系统忽略目录写权限，跳过权限用例")
	}

	override, _ := json.Marshal(map[string]string{"inbox": inbox, "root": root})
	j := Default.StartOrganize(true, "整理预检", override)
	if j == nil {
		t.Skip("扫描槽位被其他任务占用，跳过")
	}
	status := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status = j.GetStatus()
		if status == "done" || status == "error" || status == "cancelled" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status != "error" {
		t.Fatalf("只读待整理目录 + 删除源文件应在预检阶段失败，实际状态 %q", status)
	}
	snap := j.Snapshot()
	msg := snap.Message
	if !strings.Contains(msg, "不可读取或不可写入") {
		t.Fatalf("失败原因应指向待整理目录权限，实际 %q", msg)
	}
	// 一个文件都不能动：源文件还在，目标根仍为空。
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("预检失败不应搬动源文件：%v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("预检失败时目标根不应出现文件：%v / %d 项", err, len(entries))
	}
}
