//go:build windows

package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// setPermissiveTestDACL 模拟升级前数据目录的宽松继承权限：给目录加上 Users
// 可读的继承 ACE，之后创建的文件会把它复制到自己的 DACL 里。
func setPermissiveTestDACL(t *testing.T, dir string) {
	t.Helper()
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	usersSID, err := windows.StringToSid("S-1-5-32-545")
	if err != nil {
		t.Fatal(err)
	}
	systemSID, err := windows.StringToSid("S-1-5-18")
	if err != nil {
		t.Fatal(err)
	}
	adminsSID, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		t.Fatal(err)
	}
	sids := []*windows.SID{tu.User.Sid, systemSID, adminsSID, usersSID}
	var pinner runtime.Pinner
	defer pinner.Unpin()
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sids))
	for _, sid := range sids {
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDataDirACLResetCommandUsesCurrentDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data dir")
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	t.Cleanup(InitPathsForTest)
	got := DataDirACLResetCommand()
	want := `icacls "` + dir + `" /reset /T`
	if got != want {
		t.Fatalf("ACL 重置命令应使用当前数据目录：want %q, got %q", want, got)
	}
}

// 数据目录的受保护 DACL 必须只保留当前账户、SYSTEM、Administrators 三项，并被新文件继承。
// 升级前已经存在的文件/子目录也必须一起收紧，不能保留 Users 等旧继承 ACE。
func TestSecureDirACLProtectsDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	setPermissiveTestDACL(t, dir)
	oldChild := filepath.Join(dir, "config.json")
	if err := os.WriteFile(oldChild, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDir := filepath.Join(dir, "covers")
	if err := os.MkdirAll(filepath.Join(oldDir, "obj"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "old.jpg"), []byte("jpg"), 0o600); err != nil {
		t.Fatal(err)
	}
	nestedDir := filepath.Join(oldDir, "obj")
	if err := os.WriteFile(filepath.Join(nestedDir, "old-nested.jpg"), []byte("jpg"), 0o600); err != nil {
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
	// 升级前已存在的根目录文件与各层级目录必须已被收紧，不能保留旧 Users ACE。
	checkDACL(oldChild, true)
	checkDACL(oldDir, true)
	checkDACL(nestedDir, true)
	// 历史缓存文件不逐个改 ACL，但目录 DACL 重置会传播到已有后代，
	// 旧 Users ACE 同样要被替换。
	checkDACL(filepath.Join(oldDir, "old.jpg"), false)
	checkDACL(filepath.Join(nestedDir, "old-nested.jpg"), false)

	newChild := filepath.Join(dir, "new-config.json")
	if err := os.WriteFile(newChild, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkDACL(newChild, false)
	// 旧子目录及其嵌套目录里之后新建的缓存文件也要继承新的受保护权限。
	newInOldDir := filepath.Join(oldDir, "new.jpg")
	if err := os.WriteFile(newInOldDir, []byte("jpg"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkDACL(newInOldDir, false)
	newInNested := filepath.Join(nestedDir, "new-nested.jpg")
	if err := os.WriteFile(newInNested, []byte("jpg"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkDACL(newInNested, false)
}
