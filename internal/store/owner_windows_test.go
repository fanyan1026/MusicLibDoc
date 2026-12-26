//go:build windows

package store

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 数据目录的受保护 DACL 必须只保留当前账户、SYSTEM、Administrators 三项，并被新文件继承。
func TestSecureDirACLProtectsDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := secureDirACL(dir); err != nil {
		t.Fatalf("设置数据目录 ACL 失败：%v", err)
	}
	checkDACL := func(path string, wantProtected bool) {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatalf("读取 %s 的安全描述符失败：%v", path, err)
		}
		control, _, err := sd.Control()
		if err != nil {
			t.Fatal(err)
		}
		if wantProtected && control&windows.SE_DACL_PROTECTED == 0 {
			t.Fatalf("%s 的 DACL 应为受保护状态，control=%#x", path, control)
		}
		acl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		if acl == nil || acl.AceCount != 3 {
			t.Fatalf("%s 应恰好有 3 条 ACE，实际 %+v", path, acl)
		}
		tu, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{
			tu.User.Sid.String(): true,
			"S-1-5-18":           true,
			"S-1-5-32-544":       true,
		}
		for i := 0; i < int(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, uint32(i), &ace); err != nil { // #nosec G115 -- AceCount 是 uint16，远小于 uint32 上限
				t.Fatal(err)
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !want[sid.String()] {
				t.Fatalf("%s 出现非预期 SID：%s", path, sid.String())
			}
		}
	}
	checkDACL(dir, true)

	child := filepath.Join(dir, "config.json")
	if err := os.WriteFile(child, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkDACL(child, false)
}
