package scan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/fswalk"
)

// WalkFiles 是遍历入口，测试会替换它注入「读不了的目录」。
var WalkFiles = walkFollow

// walkFollow 保留 filepath.WalkFunc 形状，实际遍历、目录去重与软链跟进由
// fswalk 统一实现。路径授权仍由 iterFilesIn 的回调决定（返回 SkipDir 阻止读取）；
// 文件软链与重复目录通过同一个回调上报，合并阶段据此保留旧记录。
func walkFollow(root string, fn filepath.WalkFunc) error {
	return fswalk.Walk(root, fswalk.Options{
		FollowDirLinks: true,
		LinkAllowed:    func(string) bool { return true },
		OnDir: func(e fswalk.Entry) error {
			return walkCallback(fn, e, nil, true)
		},
		OnDirRead: func(e fswalk.Entry, entries []os.DirEntry) error {
			prefillCoverCache(e.Path, entries, e.Info.ModTime().UnixNano())
			return nil
		},
		OnDuplicate: func(e fswalk.Entry) error {
			return walkCallback(fn, e, errDuplicateDirSkipped, true)
		},
		OnFile: func(e fswalk.Entry) error {
			if e.Kind == fswalk.KindFileLink {
				return walkCallback(fn, e, errFileSymlinkSkipped, false)
			}
			return walkCallback(fn, e, nil, false)
		},
		OnError: func(e fswalk.Entry, err error) error {
			return walkCallback(fn, e, err, e.IsDir())
		},
	})
}

// walkCallback 把 filepath.WalkFunc 的返回值翻译成 fswalk 控制流：
// SkipDir 对目录表示跳过子树、对文件/重复目录/错误记录表示继续；SkipAll 透传。
func walkCallback(fn filepath.WalkFunc, e fswalk.Entry, err error, isDir bool) error {
	cerr := fn(e.Path, e.Info, err)
	if cerr == nil {
		return nil
	}
	if errors.Is(cerr, filepath.SkipDir) {
		if isDir && err == nil {
			return fs.SkipDir
		}
		return nil
	}
	if errors.Is(cerr, filepath.SkipAll) {
		return fs.SkipAll
	}
	return cerr
}

// walkResolve 把 Lstat 的 info 解析成「目标」的 info。
// 返回 isDirLink 表示这是一个指向目录的软链（需要跟进去）。
// 目前只供 isDirLinkPath 判断单个路径是否为目录软链/junction；遍历本身走 fswalk。
func walkResolve(p string, info os.FileInfo) (os.FileInfo, bool, error) {
	isLink := info.Mode()&os.ModeSymlink != 0
	if !isLink && !info.IsDir() && atomicfs.MaybeDirLink(info) {
		// Windows 的目录 junction 不会被 Go 报成 ModeSymlink（也不算 IsDir），
		// 只对带重解析点标记的条目再 Stat 一次；普通文件不再额外 stat。
		if ti, err := os.Stat(p); err == nil && ti.IsDir() {
			return ti, true, nil
		}
	}
	if !isLink {
		return info, false, nil
	}
	ti, err := os.Stat(p)
	if err != nil {
		return info, false, err
	}
	return ti, ti.IsDir(), nil
}
