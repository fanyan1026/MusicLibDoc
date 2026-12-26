//go:build windows

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
)

// PreserveOwner 在 Windows 上不改变文件属主（ACL/owner 语义不同）。
func PreserveOwner(tmp, target string) {}

// secureDirACL 把数据目录的 DACL 设为受保护状态，只授予当前账户、SYSTEM 与
// Administrators 完全控制，并让子目录/文件继承。Windows 没有 Unix 0600 语义，
// 数据目录放在公共位置时，受保护 DACL 才能挡住同机其他账户读取配置与初始凭据。
//
// 只收紧目录本身不够：升级前已存在的 config.json、initial-password.txt、
// setup-code.txt 仍带着从旧父目录继承的宽松 ACE（Windows 不会因为父目录换成
// 受保护 DACL 就自动清掉这些子文件的旧继承项）。这里把数据目录根下的已有
// 文件与子目录一并收紧；子目录只改目录 DACL，新写入的缓存文件会继承新权限，
// 避免启动时递归遍历十万张封面拖慢启动。
func secureDirACL(dir string) error {
	if dir == "" {
		return errors.New("数据目录为空")
	}
	if err := applyProtectedACL(dir, true); err != nil {
		return fmt.Errorf("写入数据目录 ACL 失败：%w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("读取数据目录项失败：%w", err)
	}
	var firstErr error
	for _, ent := range entries {
		if ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		child := filepath.Join(dir, ent.Name())
		isDir := ent.IsDir()
		if !isDir {
			info, ierr := ent.Info()
			if ierr != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", child, ierr)
				}
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
		}
		if aerr := applyProtectedACL(child, isDir); aerr != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", child, aerr)
		}
	}
	return firstErr
}

func applyProtectedACL(path string, isDir bool) error {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("读取当前用户 SID 失败：%w", err)
	}
	systemSID, err := windows.StringToSid("S-1-5-18")
	if err != nil {
		return fmt.Errorf("解析 SYSTEM SID 失败：%w", err)
	}
	adminsSID, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		return fmt.Errorf("解析 Administrators SID 失败：%w", err)
	}
	sids := []*windows.SID{tu.User.Sid, systemSID, adminsSID}
	types := []windows.TRUSTEE_TYPE{
		windows.TRUSTEE_IS_USER,
		windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
		windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
	}
	var pinner runtime.Pinner
	defer pinner.Unpin()
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sids))
	// FILE_ALL_ACCESS：目录与文件完全控制，避免 GENERIC_ALL 被系统拆成多条 ACE。
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF
	inherit := uint32(windows.NO_INHERITANCE)
	if isDir {
		inherit = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	for i, sid := range sids {
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inherit,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  types[i],
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("构造 ACL 失败：%w", err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		return fmt.Errorf("写入 ACL 失败：%w", err)
	}
	return nil
}
