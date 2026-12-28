package scan

import (
	"os"
	"path/filepath"
)

// WalkFiles 是遍历入口，测试会替换它注入「读不了的目录」。
var WalkFiles = walkFollow

// walkFollow 和 filepath.Walk 一致，唯一区别是「指向目录的软链接」会被跟进。
// 曲库常见做法是把一张专辑软链到另一个卷（/音乐/歌手/叶惠美 -> /vol2/pool/xxx）：
// filepath.Walk 用 Lstat，不跟软链，这样的目录既不是 IsDir() 也没有音频扩展名，
// 会被当成普通文件静默丢掉——整库替换后这些曲目算「已删除」，人工标记、核对
// 结论、专辑匹配一起没了。跟进时按真实目录文件标识去重，软链成环不会无限递归。
func walkFollow(root string, fn filepath.WalkFunc) error {
	visited := newWalkVisitedSet()
	var walk func(p string) error
	walk = func(p string) error {
		return walkNode(p, fn, visited, walk)
	}
	err := walk(root)
	if err == filepath.SkipAll || err == filepath.SkipDir {
		// 与 filepath.Walk 一致：这两个哨兵都表示「停在这里，不算失败」。
		return nil
	}
	return err
}

// walkNode 遍历单个目录节点：跳过文件软链、按文件标识去重，再递归子目录。
func walkNode(p string, fn filepath.WalkFunc, visited *walkVisitedSet, walk func(string) error) error {
	linkInfo, lerr := os.Lstat(p)
	if lerr != nil {
		return fn(p, nil, lerr)
	}
	info, isDirLink, terr := walkResolve(p, linkInfo)
	if terr != nil {
		// 断链：按「读不到」上报，进 SkippedDirs 保住旧记录。
		return fn(p, linkInfo, terr)
	}
	// 只跟进「指向目录」的软链（专辑软链到另一个卷）；指向文件的软链不入库，
	// 避免库内软链成为跟随读取根外文件的入口（ACL 只能查到逻辑路径）。跳过同时
	// 上报 skipped：合并时 PreserveSkippedRecords 据此保住旧记录，不能直接丢掉，
	// 否则人工标记、歌词关联、匹配元数据会随旧记录一起被当成已删除清掉。
	if linkInfo.Mode()&os.ModeSymlink != 0 && !isDirLink {
		return fn(p, linkInfo, errFileSymlinkSkipped)
	}
	// 只有目录需要去重：根内自链（/music/A-链接/Album -> /music/Z-真实/Album）
	// 在软链名先遍历后，真实目录不能再被扫第二遍，否则同一物理文件会产生两条
	// 逻辑路径、入库成重复曲目。普通文件不会产生目录别名，不必做逐目录查重。
	var visit walkDirVisit
	if info.IsDir() {
		var dup bool
		visit, dup = visited.check(p, info)
		if dup {
			// 不能静默 return nil：未进第二遍的路径（常见是字典序靠后的真实目录，
			// 或第二个指向同一真实目录的软链别名）在本次结果里没有记录，合并阶段
			// 会把它当成已删除并把人工标记/核对结论一起清掉。按 skipped 上报，
			// 让合并阶段保留该路径下的旧记录。
			return fn(p, info, errDuplicateDirSkipped)
		}
	}
	if err := fn(p, info, nil); err != nil {
		if err == filepath.SkipDir {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	// 只有通过回调筛选、真正进入的目录才登记去重：隐藏/排除/未授权目录会以
	// SkipDir 提前返回，若此时就登记，指向同一目标的另一个合法别名会被误判
	// 为重复目录而整棵跳过。
	visited.record(visit)
	return walkChildren(p, info, fn, walk)
}

// walkChildren 读取目录并递归子项；目录读不了时交回上层记录并跳过，不影响兄弟目录。
func walkChildren(p string, info os.FileInfo, fn filepath.WalkFunc, walk func(string) error) error {
	ents, err := os.ReadDir(p)
	if err != nil {
		if cerr := fn(p, info, err); cerr != nil && cerr != filepath.SkipDir {
			return cerr
		}
		return nil
	}
	// 复用本次目录枚举预热封面缓存：扫描提交后首屏骨架构建直接命中封面路径
	// 与封面文件 mtime，不再把同一批目录重新 ReadDir/Stat 一遍。
	prefillCoverCache(p, ents, info.ModTime().UnixNano())
	for _, e := range ents {
		cerr := walk(filepath.Join(p, e.Name()))
		if cerr == filepath.SkipAll {
			return cerr
		}
		if cerr != nil && cerr != filepath.SkipDir {
			return cerr
		}
	}
	return nil
}

// walkResolve 把 Lstat 的 info 解析成「目标」的 info。
// 返回 isDirLink 表示这是一个指向目录的软链（需要跟进去）。
func walkResolve(p string, info os.FileInfo) (os.FileInfo, bool, error) {
	isLink := info.Mode()&os.ModeSymlink != 0
	if !isLink && !info.IsDir() && walkMaybeDirLink(info) {
		// Windows 的目录 junction 不会被 Go 报成 ModeSymlink（也不算 IsDir），
		// 只对带重解析点标记的条目再 Stat 一次；普通文件不再额外 stat。
		if ti, err := os.Stat(p); err == nil && ti.IsDir() {
			info, isLink = ti, true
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

// walkVisitedSet 记录本次遍历已进入的目录。优先用操作系统文件标识做 O(1)
// 查重；个别平台/句柄读取失败时退回 os.SameFile 切片，保证不漏判环。
type walkVisitedSet struct {
	ids   map[walkDirID]struct{}
	infos []os.FileInfo
}

// walkDirVisit 保存一次目录判重的结果，避免 check 和 record 各自打开文件。
type walkDirVisit struct {
	id   walkDirID
	info os.FileInfo
	byID bool
}

func newWalkVisitedSet() *walkVisitedSet {
	return &walkVisitedSet{ids: map[walkDirID]struct{}{}}
}

// check 只判断目录是否已进入过，不登记；调用方在目录真正被接受后再 record。
func (s *walkVisitedSet) check(p string, info os.FileInfo) (walkDirVisit, bool) {
	if id, ok := walkDirIDOf(p, info); ok {
		_, exists := s.ids[id]
		return walkDirVisit{id: id, info: info, byID: true}, exists
	}
	for _, v := range s.infos {
		if os.SameFile(info, v) {
			return walkDirVisit{info: info}, true
		}
	}
	return walkDirVisit{info: info}, false
}

func (s *walkVisitedSet) record(v walkDirVisit) {
	if v.byID {
		s.ids[v.id] = struct{}{}
		return
	}
	s.infos = append(s.infos, v.info)
}
