package organize

// 回滚与清理：撤销整理项、随行文件归位、空目录修剪。
import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// RevertItem 把已落位的文件搬回源路径。撤销也走同一套校验：
// 复制成半成品、校验可读、再提交、最后删掉库里的那份。
// root 用来界定「清理空目录」的上界，绝不越过音乐库根。
// srcDirs 是允许的源目录白名单（待整理目录 + 音乐目录）：账本里的 Src 正常
// 由服务端生成、可信，但撤销本质是「往 Src 方向写文件」，一旦账本被污染
// （旧版本迁移、手工改 intake.json），这里就成了任意路径写入，所以落位
// 目标必须再走一次 SafeInside。
// ErrRevertNeedsConfirm 表示账本记录的文件指纹缺失或与库里当前文件不符，
// 自动撤销可能搬错歌，必须交人工确认后处理。
var ErrRevertNeedsConfirm = errors.New("撤销需要人工确认")

// ErrRevertLegacyNoFingerprint 表示旧账本或旧版刷新失败留下的记录缺少内容指纹；
// 与指纹不符不同，这类记录允许用户二次确认后按大小/mtime 辅助判断再撤销，
// 界面应显示为“可确认撤销”。
var ErrRevertLegacyNoFingerprint = errors.New("旧账本缺少文件指纹，可确认后撤销")

// ErrRevertPartial 表示音频已退回原目录，但执行过程带备注（例如库内源文件
// 未能删除），不能当作完全成功把账本结案。
var ErrRevertPartial = errors.New("撤销未完全完成")

// ErrRevertConflict 表示原位置已有同名但内容/状态不一致的文件，保留两份交人工
// 核对；它同时命中 ErrRevertPartial，但不应提示用户“可重试撤销”。
var ErrRevertConflict = fmt.Errorf("%w：核对发现内容冲突", ErrRevertPartial)

// ErrRevertPartialIO 表示撤销处于“两份文件并存、需要续作核对”的部分状态，
// 但本次 stat/读取校验因 I/O 失败无法继续。它不包装成 ErrRevertPartial，
// 保留 I/O 与内容冲突的区别，上层据此给出可重试提示。
var ErrRevertPartialIO = errors.New("撤销部分完成，但核对文件状态失败")

// wrapPartialRevertIO 保留租约失效的专用分类，其余 I/O 错误归为可重试的核对失败。
func wrapPartialRevertIO(err error, context string) error {
	if errors.Is(err, ErrLeaseExpired) {
		return ErrLeaseExpired
	}
	if context != "" {
		return fmt.Errorf("%w：%s：%w", ErrRevertPartialIO, context, err)
	}
	return fmt.Errorf("%w：%w", ErrRevertPartialIO, err)
}

func RevertItem(src, dst, root string, srcDirs []string, expectSize, expectMTime int64) error {
	return revertItem(src, dst, root, srcDirs, expectSize, expectMTime, "", false)
}

// RevertItemConfirmed 与 RevertItem 相同，但允许 confirmLegacy 为 true 时对
// 缺少内容指纹的旧账本或旧版刷新失败记录放行（用户已二次确认）；
// 指纹不符（有指纹但与当前文件不一致）仍拒绝。
func RevertItemConfirmed(src, dst, root string, srcDirs []string, expectSize, expectMTime int64, confirmLegacy bool, alive ...func() bool) error {
	return revertItem(src, dst, root, srcDirs, expectSize, expectMTime, "", confirmLegacy, alive...)
}

// RevertItemFingerprint 在大小/mtime 之外再校验内容指纹：支持 s1: 采样指纹
// 与旧版完整 SHA-256，按期望指纹格式分流；expectHash 为空表示账本缺少内容指纹，
// 默认要求人工确认（confirmLegacy=true）才允许继续按大小/mtime 辅助判断。
func RevertItemFingerprint(src, dst, root string, srcDirs []string, expectSize, expectMTime int64, expectHash string, confirmLegacy bool, alive ...func() bool) error {
	return revertItem(src, dst, root, srcDirs, expectSize, expectMTime, expectHash, confirmLegacy, alive...)
}

func leaseAlive(alive func() bool) bool { return alive == nil || alive() }

func revertItem(src, dst, root string, srcDirs []string, expectSize, expectMTime int64, expectHash string, confirmLegacy bool, alive ...func() bool) error {
	var aliveFn func() bool
	if len(alive) > 0 {
		aliveFn = alive[0]
	}
	// 一次撤销从校验到落位复用同一份根策略快照，避免逐目录/逐阶段重复编译。
	policy := store.NewRootPolicy(srcDirs)
	if err := validateRevertPathsWithPolicy(policy, src, dst); err != nil {
		return err
	}
	if !leaseAlive(aliveFn) {
		return ErrLeaseExpired
	}
	st, err := os.Stat(dst)
	if err != nil {
		// 上一次撤销已把音频搬回原位、但账本保存失败：重试时目标已不存在且
		// 原位置文件与入库指纹一致，按已完成收口，避免用户卡在报错里无法结案。
		if errors.Is(err, os.ErrNotExist) && revertAlreadyRestored(src, expectSize, expectMTime, expectHash, confirmLegacy) {
			PruneEmptyDirs(filepath.Dir(dst), root)
			return nil
		}
		return fmt.Errorf("库里的文件已不存在：%w", err)
	}
	// 撤销只按路径搬文件是不够的：这条路径后来被「覆盖入库」换成了另一首歌，
	// 旧记录还指着它，搬走的就是别人的文件。优先比大小；旧账本没有大小时用
	// mtime 兜底；有内容哈希时再比对内容；都没有就不能证明还是同一首，宁可拒绝。
	if err := checkRevertFingerprint(dst, st, expectSize, expectMTime, expectHash, confirmLegacy); err != nil {
		return err
	}
	// 上一次撤销部分完成（音频已回到原位置，但库内源文件没删掉）时会留下两份；
	// 内容一致就清掉库内那份完成续作，内容不同则保留两份交人工核对，绝不覆盖。
	if done, err := finishPartialRevert(src, dst, root, st, aliveFn); done || err != nil {
		return err
	}
	return moveRevertItem(src, dst, root, policy, aliveFn)
}

func validateRevertPathsWithPolicy(policy *store.RootPolicy, src, dst string) error {
	if src == "" || dst == "" {
		return errors.New("记录缺少源或目标路径")
	}
	if !policy.CheckStrict(src).Allow {
		return errors.New("记录里的源路径不在待整理目录或音乐目录内，已拒绝撤销")
	}
	if !policy.CheckStrict(dst).Allow {
		return errors.New("记录里的库内目标路径不在待整理目录或音乐目录内，已拒绝撤销")
	}
	return nil
}

func checkRevertFingerprint(path string, st os.FileInfo, expectSize, expectMTime int64, expectHash string, confirmLegacy bool) error {
	switch {
	case expectSize > 0 && st.Size() != expectSize:
		return fmt.Errorf("%w：库里该路径的文件已不是当初入库的那一首（当前 %d 字节，入库记录 %d 字节），已拒绝撤销，以免搬错歌",
			ErrRevertNeedsConfirm, st.Size(), expectSize)
	case expectSize <= 0 && expectMTime > 0 && st.ModTime().UnixNano() != expectMTime:
		return fmt.Errorf("%w：库里该路径的文件修改时间与入库记录不一致，已拒绝撤销，以免搬错歌", ErrRevertNeedsConfirm)
	case expectHash == "" && !confirmLegacy:
		// 没有内容哈希就无法确认同大小文件仍是同一首；旧账本只能由用户明确确认后
		// 才按大小/mtime 辅助判断，不能自动放行。
		return fmt.Errorf("%w：%w：入库记录缺少内容指纹，无法确认仍是同一首，请确认后再撤销",
			ErrRevertNeedsConfirm, ErrRevertLegacyNoFingerprint)
	}
	if expectHash != "" {
		// 落位记录是完整 SHA-256，标签/封面改写后的 DstHash 是 s1: 采样指纹：
		// 按期望格式分流，旧账本完整哈希仍全量校验兼容。
		ok, err := intake.FingerprintMatches(path, expectHash)
		if err != nil {
			return fmt.Errorf("%w：无法读取库内文件内容指纹，已拒绝自动撤销：%v", ErrRevertNeedsConfirm, err)
		}
		if !ok {
			return fmt.Errorf("%w：库里该路径的文件内容与入库记录不一致（内容指纹失配），已拒绝撤销，以免搬错歌", ErrRevertNeedsConfirm)
		}
	}
	return nil
}

func revertAlreadyRestored(src string, expectSize, expectMTime int64, expectHash string, confirmLegacy bool) bool {
	// Lstat 不跟随最后一级软链：指向库内文件的软链不是“已恢复的原文件”。
	st, err := os.Lstat(src)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	return checkRevertFingerprint(src, st, expectSize, expectMTime, expectHash, confirmLegacy) == nil
}

// finishPartialRevert 续作上次部分完成的撤销。返回 done=false 表示原位置没有文件，
// 由 moveRevertItem 走正常落位；done=true 时 err 为 nil 表示已完结，否则保留活跃账本。
func finishPartialRevert(src, dst, root string, dstBefore os.FileInfo, alive func() bool) (bool, error) {
	if !leaseAlive(alive) {
		return true, ErrLeaseExpired
	}
	unlock := store.LockPaths(dst, src)
	defer unlock()
	if !leaseAlive(alive) {
		return true, ErrLeaseExpired
	}
	dstNow, err := os.Stat(dst)
	if err != nil {
		return true, wrapPartialRevertIO(err, "无法确认库里的文件状态")
	}
	if !sameSourceSnapshot(dstBefore, dstNow) {
		return true, fmt.Errorf("%w：核对期间库内文件发生变化，已保留两份，请核对后忽略", ErrRevertConflict)
	}
	// 用 Lstat 检查原位置，避免账本被污染成「src 是指向 dst 的软链」时把
	// 同一个文件当成已恢复，随后删掉 dst 只留下悬空软链。
	srcInfo, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, wrapPartialRevertIO(err, "无法确认原位置文件状态")
	}
	if !srcInfo.Mode().IsRegular() {
		return true, fmt.Errorf("%w：原位置已有同名非文件，请核对后忽略或手动处理", ErrRevertConflict)
	}
	sameContent, err := sameRevertContentChecked(src, dst, alive)
	if err != nil {
		return true, wrapPartialRevertIO(err, "")
	}
	if !sameContent {
		return true, fmt.Errorf("%w：原位置已有内容不同的同名文件，已保留两份，请核对后忽略或手动处理", ErrRevertConflict)
	}
	same, err := sourceStillOriginal(dst, dstBefore)
	if err != nil {
		return true, wrapPartialRevertIO(err, "核对期间无法确认库内文件状态")
	}
	if !same {
		return true, fmt.Errorf("%w：核对期间库内文件发生变化，已保留两份，请核对后忽略", ErrRevertConflict)
	}
	if !leaseAlive(alive) {
		return true, ErrLeaseExpired
	}
	if err := os.Remove(dst); err != nil {
		detail := storage.DescribeFSAccessError(err, filepath.Dir(dst), true)
		return true, fmt.Errorf("%w：原位置已恢复，但清理库内源文件失败：%s", ErrRevertPartial, detail)
	}
	PruneEmptyDirs(filepath.Dir(dst), root)
	return true, nil
}

// sameRevertContentChecked 按块比较两个文件，并在每块前检查租约；
// 避免撤消退化为把整首音频读进内存。大小不同或内容不同返回 (false,nil)，
// 权限/IO 错误必须返回 error，不能被当成“内容冲突”。
func sameRevertContentChecked(a, b string, alive func() bool) (bool, error) {
	fa, err := os.Open(a) // #nosec G304 -- a/b 均通过 SafeInside 白名单校验
	if err != nil {
		return false, fmt.Errorf("打开待核对文件失败：%w", err)
	}
	defer fa.Close()
	fb, err := os.Open(b) // #nosec G304 -- 同上
	if err != nil {
		return false, fmt.Errorf("打开库内文件失败：%w", err)
	}
	defer fb.Close()
	sa, err := fa.Stat()
	if err != nil {
		return false, fmt.Errorf("读取待核对文件信息失败：%w", err)
	}
	sb, err := fb.Stat()
	if err != nil {
		return false, fmt.Errorf("读取库内文件信息失败：%w", err)
	}
	if sa.Size() != sb.Size() {
		return false, nil
	}
	bufA := make([]byte, 64<<10)
	bufB := make([]byte, 64<<10)
	for {
		if !leaseAlive(alive) {
			return false, ErrLeaseExpired
		}
		na, ea := io.ReadFull(fa, bufA)
		nb, eb := io.ReadFull(fb, bufB)
		doneA, err := revertReadDone(ea)
		if err != nil {
			return false, fmt.Errorf("读取待核对文件失败：%w", err)
		}
		doneB, err := revertReadDone(eb)
		if err != nil {
			return false, fmt.Errorf("读取库内文件失败：%w", err)
		}
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		if doneA || doneB {
			return doneA && doneB, nil
		}
	}
}

// revertReadDone 把 io.ReadFull 的返回值归一为「是否到了文件尾」；非 EOF
// 读取错误原样返回，交给调用方按 I/O 错误处理。
func revertReadDone(err error) (bool, error) {
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true, nil
	default:
		return false, err
	}
}

func moveRevertItem(src, dst, root string, policy *store.RootPolicy, alive func() bool) error {
	it := Item{
		Src:     dst,
		DstDir:  filepath.Dir(src),
		Dst:     src,
		DstName: filepath.Base(src),
	}
	// 撤销的落位目标可能在「待整理」目录，也可能在某个音乐目录，不能把
	// 音乐库根直接当 ExecOptions.Root（会误拒待整理目录）。直接从策略匹配
	// 结果选出真正包含 src 的根，并在 ExecuteItem 中复用同一策略再次校验。
	decision := policy.CheckStrict(src)
	if !decision.Allow || decision.Root == "" {
		return errors.New("记录里的源路径不在允许的目录内，已拒绝撤销")
	}
	out := ExecuteItem(it, ExecOptions{DeleteSource: true, Root: decision.Root, Policy: policy, Alive: alive})
	if out.Status != ExecPlaced {
		if out.Note == "" {
			out.Note = out.Status
		}
		for _, n := range out.Notes {
			if n.Code == "manual_write_lease_expired" {
				return ErrLeaseExpired
			}
		}
		return errors.New(out.Note)
	}
	if len(out.Notes) > 0 {
		return fmt.Errorf("%w：%s", ErrRevertPartial, out.Note)
	}
	PruneEmptyDirs(filepath.Dir(dst), root)
	return nil
}

// moveSidecar 是测试注入点；生产走 storage.MoveNoReplace。
var moveSidecar = storage.MoveNoReplace

// RevertSidecars 把随行文件从库里退回原目录：保持原文件名，目标已存在就跳过。
// 返回真退回去的路径、留在库里的路径、「专辑共用封面」的路径，以及
// 「已复制回原目录但库里源文件未能删除」的路径（跨设备移动的源残留）。
//
// 封面不属于单条记录：整理时只有第一首会把它复制进专辑目录，后面同专辑的曲目
// 都靠这一份。撤销任何一条都把 cover.jpg 搬走，会让仍在库里的整张专辑失去封面，
// 且库里没有副本，所以封面一律不退还，只在返回值里说明。
// allowedDirs 非空时先校验随行文件路径仍在允许目录内，防止被污染的账本
// 把库外任意路径的文件搬进待整理目录；不传时保持旧的宽松语义供调用方自行保证。
func RevertSidecars(sidecars []string, srcDir string, allowedDirs ...string) (moved, kept, shared, leftover []string) {
	return RevertSidecarsWithLease(sidecars, srcDir, allowedDirs, nil)
}

// RevertSidecarsWithLease 与 RevertSidecars 相同，但每处理一个随行文件前
// 检查租约；失效时立即停在当前进度，由调用方返回租约失效错误。
func RevertSidecarsWithLease(sidecars []string, srcDir string, allowedDirs []string, alive func() bool) (moved, kept, shared, leftover []string) {
	policy := store.NewRootPolicy(allowedDirs)
	for _, sc := range sidecars {
		if !leaseAlive(alive) {
			return moved, kept, shared, leftover
		}
		if IsAlbumCoverName(filepath.Base(sc)) {
			shared = append(shared, sc)
			continue
		}
		if len(allowedDirs) > 0 && !policy.CheckStrict(sc).Allow {
			kept = append(kept, sc)
			continue
		}
		dst := filepath.Join(srcDir, filepath.Base(sc))
		if _, err := os.Stat(dst); err == nil {
			kept = append(kept, sc)
			continue
		}
		if err := os.MkdirAll(srcDir, 0o755); err != nil { // #nosec G301 -- 音乐库目录需要对播放器/其他服务可读
			kept = append(kept, sc)
			continue
		}
		// 撤销时库和待整理目录可能在不同盘：裸 os.Rename 会 EXDEV，
		// 随行文件就永远留在库里。MoveNoReplace 会在跨设备时复制并校验。
		switch err := moveSidecar(sc, dst); {
		case err == nil:
			moved = append(moved, dst)
		case errors.Is(err, storage.ErrSourceKept):
			// 目标已发布并校验：算退回成功，但库里还残留一份源文件，需单独提示。
			moved = append(moved, dst)
			leftover = append(leftover, sc)
		default:
			kept = append(kept, sc)
		}
	}
	return moved, kept, shared, leftover
}

// IsAlbumCoverName 判断随行文件是不是专辑级封面（整张专辑共用，撤销时不能搬走）。
// 名单漏一个，撤销入库就会把这唯一一份封面搬回待整理目录，专辑里其余曲目
// 集体没封面（封面被搬走后再无副本可恢复）。
var albumCoverNames = map[string]bool{
	"cover.jpg": true, "cover.jpeg": true, "cover.png": true, "cover.webp": true, "cover.bmp": true,
	"folder.jpg": true, "folder.jpeg": true, "folder.png": true, "folder.bmp": true,
	"album.jpg": true, "album.jpeg": true, "album.png": true, "albumart.jpg": true,
	"albumart.jpeg": true, "albumart.png": true,
	"front.jpg": true, "front.jpeg": true, "front.png": true, "front.bmp": true,
	"封面.jpg": true, "封面.jpeg": true, "封面.png": true,
}

func IsAlbumCoverName(base string) bool {
	base = strings.ToLower(strings.TrimSpace(base))
	if albumCoverNames[base] {
		return true
	}
	// 兼容「专辑名 - cover.jpg」「专辑名 封面.png」「Album Art.jpg」这类命名：
	// 去掉扩展名和空格后，只要整名以 cover/albumart/封面 开头或结尾就算封面。
	switch filepath.Ext(base) {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp":
	default:
		return false
	}
	stem := strings.ReplaceAll(strings.TrimSuffix(base, filepath.Ext(base)), " ", "")
	for _, k := range []string{"cover", "albumart", "封面"} {
		if strings.HasPrefix(stem, k) || strings.HasSuffix(stem, k) {
			return true
		}
	}
	return false
}

// PruneEmptyDirs 从 dir 往上删空目录，到 root 为止（不删 root 本身）。
// 搬移/撤销之后调用：只删空的，有文件就不动，绝不越过音乐库根。
func PruneEmptyDirs(dir, root string) {
	root = filepath.Clean(root)
	for {
		dir = filepath.Clean(dir)
		// 用 filepath.Rel 判边界：Windows 上按大小写不敏感比较（盘符/目录名
		// 大小写写法不同也认作在根内），Unix 上行为与原来的前缀比较一致。
		rel, err := filepath.Rel(root, dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return
		}
		if dir == "." || dir == string(os.PathSeparator) {
			return
		}
		// 目录软链/junction 不能当空目录删：os.ReadDir 会跟随链接看到目标为空，
		// 再 Remove 就会把用户自己的链接条目删掉（甚至沿链继续往上清）。
		li, err := os.Lstat(dir)
		if err != nil || li.Mode()&os.ModeSymlink != 0 || atomicfs.MaybeDirLink(li) || !li.IsDir() {
			return
		}
		ents, err := os.ReadDir(dir)
		if err != nil || len(ents) > 0 {
			return
		}
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}
