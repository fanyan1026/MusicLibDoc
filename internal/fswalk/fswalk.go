package fswalk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// Kind 描述遍历节点的类型。目录软链/junction 只有在通过 LinkAllowed 后才进入。
type Kind int

const (
	KindDir Kind = iota
	KindDirLink
	KindFile
	KindFileLink
	KindBrokenLink
)

// Entry 是一次目录访问的上下文。目录节点的 Info 是解析后的目标目录信息；
// 其余节点尽量不触发额外的 Info 调用。
type Entry struct {
	Path   string
	Info   os.FileInfo
	Kind   Kind
	IsRoot bool
}

// IsDir 报告该节点是否是目录或指向目录的软链/junction。
func (e Entry) IsDir() bool { return e.Kind.isDir() }

// Options 控制一次遍历。回调返回 fs.SkipDir 可跳过当前目录子树，返回
// fs.SkipAll 可提前结束且不报错；其它非 nil 错误会中止 Walk。
type Options struct {
	// FollowDirLinks 为 true 时才跟进目录软链/junction。
	FollowDirLinks bool
	// LinkAllowed 对每个非根目录软链调用；返回 false 时静默跳过（若提供
	// OnLinkDenied 则交给调用方记录）。FollowDirLinks 为 true 且未提供时按拒绝处理。
	LinkAllowed func(path string) bool
	// OnLinkDenied 在 LinkAllowed 拒绝一个目录软链时调用。
	OnLinkDenied func(Entry) error
	// SkipName 在判断条目类型前调用；isDir 来自 DirEntry 类型位。
	SkipName func(name string, isDir bool) bool
	// SkipEntry 在解析条目类型后、去重/授权/读取前调用，适合需要判断解析后
	// 是否为目录的跳过规则（如隐藏目录软链）。返回 true 时静默跳过。
	SkipEntry func(Entry) bool
	// Stop 在每个条目处理前检查，返回 true 时提前结束且不报错。
	Stop func() bool
	// OnDir 在目录被接受后、尝试读取前调用（根目录也调用）。
	OnDir func(Entry) error
	// OnDirRead 在目录读取成功后、递归子项前调用；目录不可读时不调用。
	OnDirRead func(Entry, []os.DirEntry) error
	// OnDuplicate 在目录与本次已遍历目录指向同一文件标识时调用。
	OnDuplicate func(Entry) error
	// OnFile 处理普通文件与指向文件的软链；为 nil 时跳过文件且不读取信息。
	OnFile func(Entry) error
	// OnError 处理无法解析的条目或不可读目录；返回 nil 表示记录后继续。
	OnError func(Entry, error) error
}

type walker struct {
	opts    Options
	visited *atomicfs.DirVisitSet
}

// Walk 深度优先遍历 root。目录内容按 ReadDir 的文件名顺序处理，目录身份
// 用 atomicfs.DirVisitSet 去重，防止软链成环或同一物理目录被扫两遍。
func Walk(root string, opts Options) error {
	if root == "" {
		return nil
	}
	w := &walker{opts: opts, visited: atomicfs.NewDirVisitSet()}
	err := w.walkRoot(filepath.Clean(root))
	if errors.Is(err, fs.SkipAll) {
		return nil
	}
	return err
}

func (w *walker) stopped() bool {
	return w.opts.Stop != nil && w.opts.Stop()
}

func (w *walker) walkRoot(root string) error {
	linkInfo, err := os.Lstat(root)
	if err != nil {
		return w.report(Entry{Path: root, Kind: KindBrokenLink, IsRoot: true}, err)
	}
	entry, err := rootEntry(root, linkInfo)
	if err != nil {
		return w.report(Entry{Path: root, Kind: KindBrokenLink, Info: linkInfo, IsRoot: true}, err)
	}
	if entry == nil {
		return nil
	}
	if !entry.Kind.isDir() {
		if w.opts.OnFile == nil {
			return nil
		}
		err := w.opts.OnFile(*entry)
		if errors.Is(err, fs.SkipAll) {
			return nil
		}
		if errors.Is(err, fs.SkipDir) {
			return nil
		}
		return err
	}
	visit, _ := w.visited.Check(root, entry.Info)
	return w.walkDir(*entry, visit)
}

// rootEntry 解析根节点；根指向文件或不存在的软链时返回 nil/error。
func rootEntry(root string, li os.FileInfo) (*Entry, error) {
	isLink := li.Mode()&os.ModeSymlink != 0 || atomicfs.MaybeDirLink(li)
	if !isLink {
		if !li.IsDir() {
			return &Entry{Path: root, Info: li, Kind: KindFile, IsRoot: true}, nil
		}
		return &Entry{Path: root, Info: li, Kind: KindDir, IsRoot: true}, nil
	}
	ti, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !ti.IsDir() {
		return &Entry{Path: root, Info: ti, Kind: KindFileLink, IsRoot: true}, nil
	}
	return &Entry{Path: root, Info: ti, Kind: KindDirLink, IsRoot: true}, nil
}

func (w *walker) walkDir(entry Entry, visit atomicfs.DirVisit) error {
	if w.stopped() {
		return nil
	}
	skip, err := w.callDir(entry)
	if err != nil {
		return err
	}
	if skip {
		return nil
	}
	w.visited.Record(visit)
	entries, err := os.ReadDir(entry.Path)
	if err != nil {
		return w.report(entry, err)
	}
	if rerr := w.callDirRead(entry, entries); rerr != nil {
		if errors.Is(rerr, fs.SkipDir) {
			return nil
		}
		return rerr
	}
	return w.walkChildren(entry, entries)
}

func (w *walker) callDir(entry Entry) (bool, error) {
	if w.opts.OnDir == nil {
		return false, nil
	}
	err := w.opts.OnDir(entry)
	if errors.Is(err, fs.SkipDir) {
		return true, nil
	}
	return false, err
}

func (w *walker) callDirRead(entry Entry, entries []os.DirEntry) error {
	if w.opts.OnDirRead == nil {
		return nil
	}
	return w.opts.OnDirRead(entry, entries)
}

func (w *walker) walkChildren(parent Entry, entries []os.DirEntry) error {
	for _, ent := range entries {
		if w.stopped() {
			return nil
		}
		if w.skipEntry(ent) {
			continue
		}
		childPath := filepath.Join(parent.Path, ent.Name())
		child, err := classify(ent, childPath)
		if err != nil {
			if rerr := w.report(child, err); rerr != nil {
				return rerr
			}
			continue
		}
		if w.opts.SkipEntry != nil && w.opts.SkipEntry(child) {
			continue
		}
		if child.Kind.isDir() {
			if err := w.visitChildDir(child, childPath); err != nil {
				return err
			}
			continue
		}
		if err := w.visitFile(ent, child); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) visitFile(ent os.DirEntry, child Entry) error {
	if w.opts.OnFile == nil {
		return nil
	}
	if child.Kind == KindFile {
		fi, err := ent.Info()
		if err != nil {
			fi, err = os.Lstat(child.Path)
		}
		if err != nil {
			return w.report(Entry{Path: child.Path, Kind: KindFile}, err)
		}
		child.Info = fi
	}
	err := w.opts.OnFile(child)
	if err == nil || errors.Is(err, fs.SkipDir) {
		return nil
	}
	return err
}

func (w *walker) skipEntry(ent os.DirEntry) bool {
	return w.opts.SkipName != nil && w.opts.SkipName(ent.Name(), ent.IsDir())
}

func (w *walker) visitChildDir(child Entry, childPath string) error {
	if child.Kind == KindDirLink {
		if !w.opts.FollowDirLinks {
			return nil
		}
		if w.opts.LinkAllowed == nil || !w.opts.LinkAllowed(childPath) {
			if w.opts.OnLinkDenied != nil {
				return w.opts.OnLinkDenied(child)
			}
			return nil
		}
	}
	visit, dup := w.visited.Check(childPath, child.Info)
	if dup {
		if w.opts.OnDuplicate != nil {
			err := w.opts.OnDuplicate(child)
			if err != nil && !errors.Is(err, fs.SkipDir) {
				return err
			}
		}
		return nil
	}
	return w.walkDir(child, visit)
}

func (k Kind) isDir() bool {
	return k == KindDir || k == KindDirLink
}

func (w *walker) report(entry Entry, err error) error {
	if w.opts.OnError == nil {
		return nil
	}
	cerr := w.opts.OnError(entry, err)
	if cerr == nil || errors.Is(cerr, fs.SkipDir) {
		return nil
	}
	return cerr
}

// classify 判断单个目录项是文件、目录还是指向目录的软链/junction。
// 普通文件不调用 Stat/Info，只有目录和软链/junction 才解析目标信息。
func classify(ent os.DirEntry, path string) (Entry, error) {
	typ := ent.Type()
	if ent.IsDir() {
		return dirEntryInfo(ent, path, KindDir)
	}
	if typ&os.ModeSymlink != 0 {
		return linkEntry(path)
	}
	if runtime.GOOS == "windows" && !typ.IsRegular() {
		return windowsDirLinkOrFile(path)
	}
	return Entry{Path: path, Kind: KindFile}, nil
}

func dirEntryInfo(ent os.DirEntry, path string, kind Kind) (Entry, error) {
	fi, err := ent.Info()
	if err != nil {
		fi, err = os.Stat(path)
	}
	if err != nil {
		return Entry{Path: path, Kind: kind}, err
	}
	if atomicfs.MaybeDirLink(fi) {
		ti, err := os.Stat(path)
		if err != nil {
			return Entry{Path: path, Kind: KindBrokenLink, Info: fi}, err
		}
		if ti.IsDir() {
			return Entry{Path: path, Info: ti, Kind: KindDirLink}, nil
		}
	}
	return Entry{Path: path, Info: fi, Kind: kind}, nil
}

func linkEntry(path string) (Entry, error) {
	ti, err := os.Stat(path)
	if err != nil {
		return Entry{Path: path, Kind: KindBrokenLink}, err
	}
	if ti.IsDir() {
		return Entry{Path: path, Info: ti, Kind: KindDirLink}, nil
	}
	return Entry{Path: path, Info: ti, Kind: KindFileLink}, nil
}

func windowsDirLinkOrFile(path string) (Entry, error) {
	ti, err := os.Stat(path)
	if err != nil {
		return Entry{Path: path, Kind: KindFile}, nil
	}
	if ti.IsDir() {
		return Entry{Path: path, Info: ti, Kind: KindDirLink}, nil
	}
	return Entry{Path: path, Info: ti, Kind: KindFile}, nil
}
