package httpapi

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 建指向目录的链接：Windows 普通用户建不了 symlink，用
// junction 覆盖同一条 SafeInside 解析路径；清理时先摘链接，避免 RemoveAll 沿链接递归。
func symlinkDirOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("本机不能建目录 junction：%v\n%s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不能建目录软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

// 脏账本把 Dst 指向库外时，撤销不能把库外文件复制进待整理目录再删原文件。
func TestIntakeRevertRejectsTamperedLedgerTarget(t *testing.T) {
	env := setupIntakeEnv(t, false)
	outside := filepath.Join(t.TempDir(), "secret.mp3")
	writeFile(t, outside, "secret-audio")
	src := filepath.Join(env.inbox, "restore.mp3")
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开入库账本失败：%v", err)
	}
	e, err := led.Add(intake.Entry{
		Source: intake.SourceManual, Src: src, Dst: outside,
		Size: int64(len("secret-audio")), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatalf("写账本失败：%v", err)
	}

	rec := postJSON(t, "/api/intake/revert", `{"id":`+jsonStr(e.ID)+`}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "intake_target_outside_roots" {
		t.Fatalf("脏账本库外目标应 400 intake_target_outside_roots，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("库外文件不应被移动或删除：%v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("库外文件不应被复制进待整理目录：%v", err)
	}
}

// 改路径同理：账本里的旧位置在库外时拒绝操作，不读取也不移动库外文件。
func TestIntakeMoveRejectsTamperedLedgerTarget(t *testing.T) {
	fx := moveEnv(t, true)
	outside := filepath.Join(t.TempDir(), "secret.mp3")
	writeFile(t, outside, "secret-audio")
	e, err := fx.led.Add(intake.Entry{
		Source: intake.SourceManual, Src: filepath.Join(t.TempDir(), "origin.mp3"), Dst: outside,
		Size: int64(len("secret-audio")), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatalf("写账本失败：%v", err)
	}
	newDst := filepath.Join(fx.root, "moved.mp3")

	rec := postMove(t, map[string]any{"id": e.ID, "dst": newDst})
	if rec.Code != 400 || decodeErrCode(t, rec) != "intake_target_outside_roots" {
		t.Fatalf("脏账本库外旧位置应 400 intake_target_outside_roots，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("库外文件不应被移动：%v", err)
	}
	if _, err := os.Stat(newDst); !os.IsNotExist(err) {
		t.Fatalf("库外文件不应出现在音乐库新路径：%v", err)
	}
}

// 改标签接口只认账本里的库内目标；库外脏记录不能变成任意音频写标签入口。
func TestOrganizeTagsRejectsTamperedLedgerTarget(t *testing.T) {
	env := setupIntakeEnv(t, false)
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	writeFile(t, outside, "original")
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开入库账本失败：%v", err)
	}
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceManual, Src: filepath.Join(env.inbox, "outside.mp3"), Dst: outside,
		Status: intake.StatusPlaced,
	}); err != nil {
		t.Fatalf("写账本失败：%v", err)
	}

	rec := postJSON(t, "/api/organize/tags", `{"src":`+jsonStr(outside)+`,"title":"hacked"}`)
	if rec.Code != 400 || decodeErrCode(t, rec) != "organize_path_not_allowed" {
		t.Fatalf("脏账本库外目标改标签应 400 organize_path_not_allowed，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "original" {
		t.Fatalf("库外文件不应被改写：%q err=%v", got, err)
	}
}

// 库内软链专辑（目录软链指向另一卷）里的账本记录仍允许改路径，不能被严格
// SafeInside 误伤；直接指向库外的文件软链仍应被拒绝。
func TestIntakeMoveAllowsSymlinkedAlbumTarget(t *testing.T) {
	fx := moveEnv(t, true)
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(outsideAlbum, "01.mp3")
	writeFile(t, real, "audio")
	albumLink := filepath.Join(fx.root, "软链专辑")
	symlinkDirOrSkip(t, outsideAlbum, albumLink)
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["allowed_symlink_dirs"] = []interface{}{outsideAlbum}
		return nil
	}); err != nil {
		t.Fatalf("授权软链目标目录失败：%v", err)
	}
	logical := filepath.Join(albumLink, "01.mp3")
	e, err := fx.led.Add(intake.Entry{
		Source: intake.SourceManual, Src: filepath.Join(t.TempDir(), "源.mp3"), Dst: logical,
		Size: int64(len("audio")), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatalf("写账本失败：%v", err)
	}
	newDst := filepath.Join(fx.root, "moved.mp3")
	rec := postMove(t, map[string]any{"id": e.ID, "dst": newDst})
	if rec.Code != 200 {
		t.Fatalf("库内软链专辑记录改路径应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(newDst); err != nil {
		t.Fatalf("新路径应已落位：%v", err)
	}
	if _, err := os.Stat(real); !os.IsNotExist(err) {
		t.Fatalf("软链专辑里的旧文件应已移走：%v", err)
	}
}
