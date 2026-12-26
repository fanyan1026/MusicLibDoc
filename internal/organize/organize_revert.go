package organize

// 回滚与清理：撤销整理项、随行文件归位、空目录修剪。
import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

// ErrRevertLegacyNoFingerprint 表示旧账本缺少 size/mtime 指纹；与指纹不符不同，
// 这类记录允许用户二次确认后撤销，界面应显示为“可确认撤销”。
var ErrRevertLegacyNoFingerprint = errors.New("旧账本缺少文件指纹，可确认后撤销")

// ErrRevertPartial 表示音频已退回原目录，但执行过程带备注（例如库内源文件
// 未能删除），不能当作完全成功把账本结案。
var ErrRevertPartial = errors.New("撤销未完全完成")

func RevertItem(src, dst, root string, srcDirs []string, expectSize, expectMTime int64) error {
	return revertItem(src, dst, root, srcDirs, expectSize, expectMTime, false)
}

// RevertItemConfirmed 与 RevertItem 相同，但允许 confirmLegacy 为 true 时对
// 缺少 size/mtime 的旧账本放行；指纹不符（有指纹但与当前文件不一致）仍拒绝。
func RevertItemConfirmed(src, dst, root string, srcDirs []string, expectSize, expectMTime int64, confirmLegacy bool) error {
	return revertItem(src, dst, root, srcDirs, expectSize, expectMTime, confirmLegacy)
}

func revertItem(src, dst, root string, srcDirs []string, expectSize, expectMTime int64, confirmLegacy bool) error {
	if src == "" || dst == "" {
		return errors.New("记录缺少源或目标路径")
	}
	if !store.SafeInside(src, srcDirs) {
		return errors.New("记录里的源路径不在待整理目录或音乐目录内，已拒绝撤销")
	}
	if !store.SafeInside(dst, srcDirs) {
		return errors.New("记录里的库内目标路径不在待整理目录或音乐目录内，已拒绝撤销")
	}
	st, err := os.Stat(dst)
	if err != nil {
		return fmt.Errorf("库里的文件已不存在：%w", err)
	}
	// 撤销只按路径搬文件是不够的：这条路径后来被「覆盖入库」换成了另一首歌，
	// 旧记录还指着它，搬走的就是别人的文件。优先比大小；旧账本没有大小时用
	// mtime 兜底；两者都没有就不能证明还是同一首，宁可拒绝也不自动搬。
	switch {
	case expectSize > 0 && st.Size() != expectSize:
		return fmt.Errorf("%w：库里该路径的文件已不是当初入库的那一首（当前 %d 字节，入库记录 %d 字节），已拒绝撤销，以免搬错歌", ErrRevertNeedsConfirm, st.Size(), expectSize)
	case expectSize <= 0 && expectMTime > 0 && st.ModTime().UnixNano() != expectMTime:
		return fmt.Errorf("%w：库里该路径的文件修改时间与入库记录不一致，已拒绝撤销，以免搬错歌", ErrRevertNeedsConfirm)
	case expectSize <= 0 && expectMTime <= 0:
		if confirmLegacy {
			break
		}
		return fmt.Errorf("%w：%w：入库记录缺少文件大小和修改时间，无法确认仍是同一首，已拒绝自动撤销", ErrRevertNeedsConfirm, ErrRevertLegacyNoFingerprint)
	}
	it := Item{
		Src:     dst,
		DstDir:  filepath.Dir(src),
		Dst:     src,
		DstName: filepath.Base(src),
	}
	// 撤销的落位目标可能在「待整理」目录，也可能在某个音乐目录，不能把
	// 音乐库根直接当 ExecOptions.Root（会误拒待整理目录）。先从允许的
	// 源目录里选出真正包含 src 的那个根，让 ExecuteItem 在锁内再校验一次。
	execRoot := ""
	for _, d := range srcDirs {
		if strings.TrimSpace(d) != "" && store.SafeInside(src, []string{d}) {
			execRoot = d
			break
		}
	}
	if execRoot == "" {
		return errors.New("记录里的源路径不在允许的目录内，已拒绝撤销")
	}
	out := ExecuteItem(it, ExecOptions{DeleteSource: true, Root: execRoot})
	if out.Status != ExecPlaced {
		if out.Note == "" {
			out.Note = out.Status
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
	for _, sc := range sidecars {
		if IsAlbumCoverName(filepath.Base(sc)) {
			shared = append(shared, sc)
			continue
		}
		if len(allowedDirs) > 0 && !store.SafeInside(sc, allowedDirs) {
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
