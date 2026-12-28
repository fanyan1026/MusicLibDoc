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

// DataDirACLResetCommand 返回 Windows 上重置数据目录 ACL 的排障命令；非 Windows 为空。
// 只用于日志与管理员可见的错误 detail，不会自动执行：icacls 需要管理员权限，
// 且会重置整个数据目录的权限继承，应让用户确认后手动运行。
func DataDirACLResetCommand() string {
	dir := dataPath()
	if dir == "" {
		return `icacls "<数据目录>" /reset /T`
	}
	return `icacls "` + dir + `" /reset /T`
}

// PreserveOwner 在 Windows 上不改变文件属主（ACL/owner 语义不同）。
func PreserveOwner(tmp, target string) {}

// isMountRoot 判断真实目录是否是盘根/卷根。
func isMountRoot(real string) bool {
	clean := filepath.Clean(real)
	if clean == string(os.PathSeparator) {
		return true
	}
	vol := filepath.VolumeName(clean)
	return vol != "" && (clean == vol || clean == vol+string(os.PathSeparator))
}

// secureDirACL 把数据目录的 DACL 设为受保护状态，只授予当前账户、SYSTEM 与
// Administrators 完全控制，并让子目录/文件继承。Windows 没有 Unix 0600 语义，
// 数据目录放在公共位置时，受保护 DACL 才能挡住同机其他账户读取配置与初始凭据。
//
// 只收紧目录本身不够：升级前已存在的 config.json、initial-password.txt、
// setup-code.txt 仍带着从旧父目录继承的宽松 ACE。这里重置数据目录及所有
// 层级子目录的受保护 DACL；Windows 会把新的可继承 ACE 传播到已有后代，
// 历史缓存文件里的旧继承 ACE 会一并被替换，无需逐个文件改 ACL 拖慢启动。
// 根目录下的已有文件仍显式重置一次兜底。
func secureDirACL(dir string) error {
	if dir == "" {
		return errors.New("数据目录为空")
	}
	if err := applyProtectedACL(dir, true); err != nil {
		return fmt.Errorf("写入数据目录 ACL 失败：%w", err)
	}
	var firstErr error
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(cur)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("读取目录项失败 %s：%w", cur, err)
			}
			continue
		}
		for _, ent := range entries {
			if ent.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := filepath.Join(cur, ent.Name())
			if ent.IsDir() {
				if aerr := applyProtectedACL(child, true); aerr != nil && firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", child, aerr)
				}
				queue = append(queue, child)
				continue
			}
			if cur != dir {
				continue
			}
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
			if aerr := applyProtectedACL(child, false); aerr != nil && firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", child, aerr)
			}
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
