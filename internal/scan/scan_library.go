package scan

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// WalkFiles 是遍历入口，测试会替换它注入「读不了的目录」。
var WalkFiles = walkFollow

// walkFollow 和 filepath.Walk 一致，唯一区别是「指向目录的软链接」会被跟进。
// 曲库常见做法是把一张专辑软链到另一个卷（/音乐/歌手/叶惠美 -> /vol2/pool/xxx）：
// filepath.Walk 用 Lstat，不跟软链，这样的目录既不是 IsDir() 也没有音频扩展名，
// 会被当成普通文件静默丢掉——整库替换后这些曲目算「已删除」，人工标记、核对
// 结论、专辑匹配一起没了。跟进时按真实路径去重，软链成环不会无限递归。
func walkFollow(root string, fn filepath.WalkFunc) error {
	// 已进过的目录（按文件标识比较，软链/junction 与真实路径都算同一个）。
	// 只在「跟进软链」时线性查一次：软链数量远小于目录数，不会变成 O(n²) 热点。
	var visited []os.FileInfo
	var walk func(p string) error
	walk = func(p string) error {
		return walkNode(p, fn, &visited, walk)
	}
	err := walk(root)
	if err == filepath.SkipAll || err == filepath.SkipDir {
		// 与 filepath.Walk 一致：这两个哨兵都表示「停在这里，不算失败」。
		return nil
	}
	return err
}

// walkNode 遍历单个目录节点：跳过文件软链、按文件标识去重，再递归子目录。
func walkNode(p string, fn filepath.WalkFunc, visited *[]os.FileInfo, walk func(string) error) error {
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
	// 不论是否软链，进入前都按文件标识查重：根内自链（/music/A-链接/Album ->
	// /music/Z-真实/Album）在软链名先遍历后，真实目录不能再被扫第二遍，
	// 否则同一物理文件会产生两条逻辑路径、入库成重复曲目。
	if walkVisited(info, *visited) {
		// 不能静默 return nil：未进第二遍的路径（常见是字典序靠后的真实目录，
		// 或第二个指向同一真实目录的软链别名）在本次结果里没有记录，合并阶段
		// 会把它当成已删除并把人工标记/核对结论一起清掉。按 skipped 上报，
		// 让合并阶段保留该路径下的旧记录。
		return fn(p, info, errDuplicateDirSkipped)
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
	*visited = append(*visited, info)
	ents, err := os.ReadDir(p)
	if err != nil {
		// 目录读不了：交回上层记录并跳过，不影响兄弟目录。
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
	if !isLink && runtime.GOOS == "windows" && !info.IsDir() {
		// Windows 的目录 junction 不会被 Go 报成 ModeSymlink（也不算 IsDir），
		// 只能再 Stat 一次看目标；Linux 上没有这个开销。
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

func walkVisited(info os.FileInfo, visited []os.FileInfo) bool {
	for _, v := range visited {
		if os.SameFile(info, v) {
			return true
		}
	}
	return false
}

// isDirLinkPath 判断路径本身是否是目录软链/junction（不跟随父路径，按 Lstat）。
// 与 walkResolve 的识别口径一致，供 iterFilesIn 在递归前做白名单校验。
func isDirLinkPath(p string) bool {
	li, err := os.Lstat(p)
	if err != nil {
		return false
	}
	if li.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if runtime.GOOS == "windows" && !li.IsDir() {
		if ti, err := os.Stat(p); err == nil && ti.IsDir() {
			return true
		}
	}
	return false
}

// errFileSymlinkSkipped 表示该软链指向文件、不纳入索引。它不是 IO 失败：上报后
// 计入 skipped，合并阶段据此保留旧记录，而不是把这条路径当成已删除。
var errFileSymlinkSkipped = errors.New("symlink to file: excluded from index")

// errDuplicateDirSkipped 表示该目录与本次已遍历的另一个目录指向同一真实目录
// （软链成环或重复别名）。它不是 IO 失败，但必须进 SkippedDirs 保住旧记录。
var errDuplicateDirSkipped = errors.New("duplicate directory real path: preserved prior records")

// errSymlinkDirUnauthorized 表示库内目录软链的目标既不在已配置音乐根内，也不在
// 管理员显式授权的 allowed_symlink_dirs 中，必须停止跟进（不读取/不索引/不清理）。
var errSymlinkDirUnauthorized = errors.New("symlink directory target is not allowed: skipped")

// skippedDir 记录遍历中因权限等原因读不了、被跳过的子目录/文件。
// 单个子目录不可访问不应拖垮整个音乐根目录：直接跳过并把路径和原因写进
// 日志，让用户能自己看到是哪几个目录需要修权限。
type skippedDir struct {
	path string
	err  string
	// benign 表示设计上主动排除、不算读取失败的跳过（如文件软链不入库、
	// 重复目录别名只扫一次）；这类跳过不把 ScanResult 判成不完整。
	benign bool
}

func iterFiles(root string, skipHidden bool, excludes map[string]bool, stop func() bool) ([]string, []skippedDir, error) {
	return iterFilesIn(root, []string{root}, skipHidden, excludes, stop)
}

// iterFilesIn 与 iterFiles 相同，但显式接收允许的路径根（当前扫描根、全部配置
// 音乐根）。目录软链只有真实目标落在这些根或 allowed_symlink_dirs 内才跟进，
// 与访问层 SafeInsideLoose 使用同一口径，避免扫描索引出访问层拒绝的库外文件。
func iterFilesIn(root string, allowedRoots []string, skipHidden bool, excludes map[string]bool, stop func() bool) ([]string, []skippedDir, error) {
	var out []string
	var skipped []skippedDir
	rootClean := filepath.Clean(root)
	if len(allowedRoots) == 0 {
		allowedRoots = []string{root}
	}
	err := WalkFiles(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return recordWalkError(p, rootClean, info, err, &skipped)
		}
		if stop != nil && stop() {
			return filepath.SkipAll
		}
		// 隐藏/临时文件判断按链接名（filepath.Base(p)），不用目标 info.Name()：
		// 软链可能叫 .secret.flac / .hidden，目标却是正常音频，按目标名会绕过过滤。
		name := filepath.Base(p)
		if info.IsDir() {
			if filepath.Clean(p) == rootClean {
				return nil
			}
			// 隐藏目录无条件跳过：.acltest / .git / 系统临时目录这类不该进曲库，
			// 也不该因为读不了就把整棵扫描判失败（skip_hidden 只管隐藏文件）。
			if strings.HasPrefix(name, ".") || excludes[name] {
				return filepath.SkipDir
			}
			// 目录软链/junction 必须指向已配置音乐根或管理员显式授权的目标目录；
			// 未授权软链在这里就停止递归，不能先读目录、也不能把库外曲目送进扫描池。
			if sk, bad := unauthorizedDirSkip(p, allowedRoots); bad {
				skipped = append(skipped, sk)
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			cleanupStaleTxStage(p, name, info, allowedRoots)
			if skipHidden {
				return nil
			}
		}
		if isWriteTempName(name) {
			// 整理/覆盖写入的半成品（.名.xxx.mldtmp.mp3、.名.mldbak-xxxx.flac、
			// .cover.jpg.mldpart）。进程崩溃会留下这些文件，skip_hidden=false 时
			// 它们带音频扩展名，会被当成幽灵曲目入库。
			return nil
		}
		out = append(out, p)
		return nil
	})
	return out, skipped, err
}

func recordWalkError(p, rootClean string, info os.FileInfo, err error, skipped *[]skippedDir) error {
	if filepath.Clean(p) == rootClean {
		// 根目录本身读不了：交回上层记入 BadRoots（保护不丢）。
		return err
	}
	// 子目录/文件读不了：记下并跳过，不让一个坏目录拖垮整棵树。
	benign := errors.Is(err, errFileSymlinkSkipped) || errors.Is(err, errDuplicateDirSkipped)
	*skipped = append(*skipped, skippedDir{path: p, err: err.Error(), benign: benign})
	if info != nil && info.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func unauthorizedDirSkip(p string, allowedRoots []string) (skippedDir, bool) {
	if !isDirLinkPath(p) || store.SafeInsideLoose(p, allowedRoots) {
		return skippedDir{}, false
	}
	return skippedDir{path: p, err: errSymlinkDirUnauthorized.Error(), benign: true}, true
}

// 写入事务的留底文件（.名字.mltx-xxxx）在进程崩溃时会残留；隐藏文件不参与扫描，
// 随手清掉超过 1 小时的，避开正在写的；只清 txwrite 精确留底名，并核对路径归属。
func cleanupStaleTxStage(p, name string, info os.FileInfo, allowedRoots []string) {
	if store.IsTxStageName(name) && time.Since(info.ModTime()) > time.Hour && store.SafeInsideLoose(p, allowedRoots) {
		_ = os.Remove(p)
	}
}

// isWriteTempName 判断是否是本应用写入事务留下的临时文件。
// 判定已下沉到 store.IsWriteTempName，扫描与待整理收集共用同一口径。
func isWriteTempName(name string) bool {
	return store.IsWriteTempName(name)
}

// UnderSkipped 判断路径是否落在本次扫描跳过的目录里。
// 跳过的目录下「没扫到」不等于「已删除」，合并曲库时必须保留旧记录。
func UnderSkipped(path string, skipped []string) bool {
	if path == "" || len(skipped) == 0 {
		return false
	}
	p := filepath.Clean(path)
	for _, s := range skipped {
		if s == "" {
			continue
		}
		d := filepath.Clean(s)
		if core.SamePath(p, d) || core.PathHasPrefix(p, d) {
			return true
		}
	}
	return false
}

// legacyTrack 是旧库里按软链别名路径保存的一条记录。
type legacyTrack struct {
	rec Obj
	id  string
}

// legacyAliasTracks 找出旧库里按软链别名路径记录、主路径下还没有自己记录的曲目，
// 按主路径的曲目 ID 建索引。曲目 ID 由路径生成，同一个文件换了逻辑路径就是新 ID；
// 不做这层映射，旧记录上的人工标记、核对结论会随别名记录一起被删掉。
//
// 只认「配置里的软链别名 + 相同相对子路径」：别名在扫描时解析到同一个真实目录，
// 映射前后的路径指向同一个文件，所以不需要再逐首比对文件。
func legacyAliasTracks(cfg Obj, roots []string, prevTracks map[string]model.Track) map[string]legacyTrack {
	var out map[string]legacyTrack
	for _, root := range roots {
		for _, alias := range sameFileAliases(cfg, root) {
			for key, t := range prevTracks {
				if t.Path == "" {
					continue
				}
				p := filepath.Clean(t.Path)
				if !pathContains(alias, p) {
					continue
				}
				rel, err := filepath.Rel(alias, p)
				if err != nil {
					continue
				}
				id := TrackID(filepath.Join(root, rel))
				// 主路径已经有自己的记录时不迁移：两条记录并存说明主路径记录
				// 才是当前有效的那条，别名记录按重复数据处理。
				if _, has := prevTracks[id]; has {
					continue
				}
				if out == nil {
					out = map[string]legacyTrack{}
				}
				if _, dup := out[id]; dup {
					continue
				}
				out[id] = legacyTrack{rec: t.Obj(), id: key}
			}
		}
	}
	return out
}

// aliasStateKeys 是随曲目保存、不依赖路径的状态：人工标记、核对结论、
// 自动刮削基线。与 jobs 里扫描合并时保留的字段保持同一范围（不含 prev_id，
// 它是改名流程专用的字段）。
var aliasStateKeys = []string{
	"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
	"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
	"lossless", "auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at",
}

// inheritAliasState 把别名旧记录上的状态补到新记录里；新记录已经有的不覆盖。
func inheritAliasState(rec, legacy Obj) {
	for _, k := range aliasStateKeys {
		if _, has := rec[k]; has {
			continue
		}
		if v, ok := legacy[k]; ok {
			rec[k] = v
		}
	}
}

// remapPaths 把真实目录下的路径换回配置里的逻辑根前缀。
func remapPaths(paths []string, realRoot, logicalRoot string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := filepath.Rel(realRoot, p)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			out = append(out, p)
			continue
		}
		out = append(out, filepath.Join(logicalRoot, rel))
	}
	return out
}

func remapSkipped(list []skippedDir, realRoot, logicalRoot string) []skippedDir {
	if len(list) == 0 {
		return list
	}
	out := make([]skippedDir, 0, len(list))
	for _, sk := range list {
		rel, err := filepath.Rel(realRoot, sk.path)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			out = append(out, sk)
			continue
		}
		sk.path = filepath.Join(logicalRoot, rel)
		out = append(out, sk)
	}
	return out
}

func AudioSig(path string) []interface{} {
	return audioSigWith(path, nil)
}

func audioSigWith(path string, memo *statMemo) []interface{} {
	if st, err := statWithMemo(path, memo); err == nil {
		// 纳秒级 mtime：只到秒会漏掉「同一秒内、大小相同」的重写，
		// 增量扫描与监听扫描会继续复用旧记录。
		return []interface{}{st.Size(), st.ModTime().UnixNano()}
	}
	return []interface{}{0, 0}
}

// dropInvalidCoverRef 清掉已经失效的旧封面引用。
// 全库扫描读音频失败会沿用旧记录，但旧记录里的 cover_embedded_path 可能已经
// 被用户删掉或变成目录；继续保留会让 /api/cover 永久 404，而不是回退到内嵌封面。
func dropInvalidCoverRef(rec Obj) {
	path := core.Str(rec["cover_embedded_path"])
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return
		}
	}
	delete(rec, "cover_embedded_path")
	delete(rec, "cover_hash")
}

func LrcSigArr(path string) []interface{} {
	return lrcSigArrWith(path, nil)
}

func lrcSigArrWith(path string, memo *statMemo) []interface{} {
	if path == "" {
		return []interface{}{0, 0, ""}
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path 是已授权音乐根目录下的歌词文件，扫描阶段只读
	if err != nil {
		return []interface{}{0, 0, ""}
	}
	// ReadFile 与 Stat 之间文件可能已被删除/改名，此时 st 会是 nil，
	// 直接 st.ModTime() 会 panic。mtime 用 0 兜底即可，内容 md5 仍有效。
	mt := int64(0)
	if st, e := statWithMemo(path, memo); e == nil && st != nil {
		mt = st.ModTime().UnixNano()
	}
	return []interface{}{len(raw), mt, core.Md5Hex(raw)}
}

// LrcSigArrCached 在歌词路径、大小和 mtime 都未变时复用旧 MD5，避免增量扫描读取全部歌词。
// mtime 使用纳秒精度，避免同一秒同大小重写被误判为没变。
func LrcSigArrCached(path string, old Obj) []interface{} {
	return lrcSigArrCachedWith(path, old, nil)
}

func lrcSigArrCachedWith(path string, old Obj, memo *statMemo) []interface{} {
	if path == "" || old == nil || core.Str(old["lrc_path"]) != path {
		return lrcSigArrWith(path, memo)
	}
	st, err := statWithMemo(path, memo)
	if err != nil {
		return lrcSigArrWith(path, memo)
	}
	sig, _ := old["sig"].([]interface{})
	if len(sig) < 2 {
		return lrcSigArrWith(path, memo)
	}
	previous, _ := sig[1].([]interface{})
	if len(previous) < 3 || core.Str(previous[2]) == "" {
		return lrcSigArrWith(path, memo)
	}
	oldSize, ok := sigMtimeInt(previous[0])
	if ok && oldSize == st.Size() && sigMtimeMatches(previous[1], st.ModTime().UnixNano()) {
		// 旧库/旧断点里的 mtime 可能是秒级，或经 JSON 读回后是 float64
		// （纳秒值超过 2^53，直接和精确 int64 比较会几乎永远不相等）。
		// 命中时把 mtime 升级成当前纳秒值，下一次增量就能按精确值比较；
		// 这里只复用旧 MD5，不读歌词正文。
		out := append([]interface{}{}, previous...)
		out[1] = st.ModTime().UnixNano()
		return out
	}
	return lrcSigArrWith(path, memo)
}

func SameSig(a, b interface{}) bool {
	ja, _ := json.Marshal(normalizeSigNumbers(a))
	jb, _ := json.Marshal(normalizeSigNumbers(b))
	return string(ja) == string(jb)
}

// SigKey 返回可持久化的稳定签名键：数组签名先做 JSON 数值归一，再编码成 JSON，
// 内存里的 int64 与 SQLite 读回的 float64 得到同一串；非数组签名（测试或旧数据
// 里的纯字符串）保持 core.Str 原文，避免改变已有字符串签名的比较口径。
func SigKey(v interface{}) string {
	if _, ok := v.([]interface{}); !ok {
		return core.Str(v)
	}
	raw, err := json.Marshal(normalizeSigNumbers(v))
	if err != nil {
		return core.Str(v)
	}
	return string(raw)
}

// SigText 返回旧版 core.Str 在数值归一后生成的签名文本，仅用于兼容升级前
// 已经写进 auto_sig/auto_try_sig 的旧格式基线。
func SigText(v interface{}) string {
	return core.Str(normalizeSigNumbers(v))
}

// normalizeSigNumbers 把签名经过一次 JSON 往返归一：内存里的 AudioSig 用 int64，
// 从库里/断点里读回来的数字是 float64，直接 Marshal 会因 1e+18 与整数写法不同而误判变更。
func normalizeSigNumbers(v interface{}) interface{} {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

// TrackSig 是曲目签名的唯一构造入口。扫描阶段和单曲复检必须用同一套元素，
// 否则 SameSig 因元素个数不同永远返回 false：复检过的曲目下次扫描会失去
// reused 快路径，auto_try_sig 也会被误判为文件已变更而重置重试次数。
func TrackSig(path string, lrcSig []interface{}, cfg Obj) []interface{} {
	return trackSigWith(path, lrcSig, cfg, nil)
}

func trackSigWith(path string, lrcSig []interface{}, cfg Obj, memo *statMemo) []interface{} {
	return []interface{}{audioSigWith(path, memo), lrcSig, RulesVer, core.NormalizeBiMode(core.Str(cfg["bi"]))}
}

type ScanResult struct {
	// Tracks 是扫描结果的唯一数据源，不再暴露
	// 可回写 Tracks 的可变兼容视图。
	Tracks []model.Track
	// ChangedIDs 是本次扫描相对旧库需要写回 SQLite 的曲目 ID（未复用 + 收尾变更）。
	ChangedIDs map[string]bool
	Orphans    []string
	Stats      Obj
	// BadRoots 记录本次不可访问的音乐根目录。只要有任一目录不可用，
	// 扫描结果就是「残缺」的，调用方绝不能用它整库替换，否则挂载点/存储池
	// 临时离线时会把对应曲目从曲库里删掉。
	BadRoots []string
	// Stopped 表示扫描被取消（shouldStop 触发）而提前结束，结果是半份数据。
	Stopped bool
	// SkippedDirs 是遍历中因权限/IO 读不了而被跳过的子目录（或文件）。
	// 这些路径下的旧记录在本次结果里「恰好不存在」，调用方绝不能据此删记录。
	SkippedDirs []string
	// Incomplete 表示本次扫描不完整：被中断、有坏根，或存在读取失败/断链被跳过的
	// 路径（不含文件软链、重复目录别名这类设计上主动排除的 benign 跳过）。
	// 损坏保护下的整库恢复必须要求 !Incomplete。
	Incomplete bool
	// AliasCarried 记录本次从旧别名路径迁移过来的曲目：键是主路径的新曲目 ID，
	// 值是旧库里软链别名路径下的旧 ID。它们不是新入库的文件，入库账本等
	// 「按新增统计」的逻辑要排除这些 ID。
	AliasCarried map[string]string
	// coverSession 只在延迟提交模式随结果交给调用方；曲库写入结束后必须 Release。
	coverSession *embeddedCoverSession
}

// FlushEmbeddedCovers 在调用方确认要提交曲库后批量写封面，并清掉失败路径。
// 取消、坏根、空扫描或 dry-run 不调用本方法，直接 ReleaseEmbeddedCovers 即可。
func (r *ScanResult) FlushEmbeddedCovers() {
	if r.coverSession == nil {
		return
	}
	failed, failedPaths := flushEmbeddedCoverWork(&r.coverSession.work, r.coverSession.pin)
	tracks := model.TracksToObj(r.Tracks)
	if dropped := DropFailedEmbeddedCovers(tracks, failedPaths); dropped > 0 {
		Logf("WARN", "Cleared embedded cover fields on "+strconv.Itoa(dropped)+" tracks whose saved cover failed")
		r.Tracks = model.TracksFromObj(tracks)
	}
	if failed > 0 {
		Logf("WARN", "Total "+strconv.Itoa(failed)+" embedded covers failed to save; check write permission on data/covers/obj")
	}
	r.Stats["cover_failed"] = failed
}

// ReleaseEmbeddedCovers 释放本次扫描的全部 pin 与未提交暂存，重复调用安全。
func (r *ScanResult) ReleaseEmbeddedCovers() {
	if r.coverSession == nil {
		return
	}
	r.coverSession.release()
	r.coverSession = nil
}

// Progress 是一次扫描进度事件。Text 是中文兜底，Code/Params 给前端按
// @job/<code> 本地化：只有「固定句式 + 计数」这类进度带 Code，逐文件进度
// 只带文件名，交回去会让英文界面拼出半截中文句。
type Progress struct {
	Text   string
	Code   string
	Params Obj
}

// ProgressFunc 报告扫描进度；done/total 用于进度条，Progress 用于文案。
type ProgressFunc func(done, total int, p Progress)

// ScanLibraryDeferred 供任务层使用：封面暂存与 pin 随结果返回，确认提交后再 flush。
// 该入口启用扫描断点续扫（仅全库任务，局部 watch 扫描不使用断点）。
// 可选的 logf 由任务执行器注入，让扫描内告警带上任务 ID；省略时回退包级 Logf。
func ScanLibraryDeferred(cfg Obj, prev *model.Library, full bool, progress ProgressFunc, shouldStop func() bool, logf ...func(level, msg string)) ScanResult {
	return scanLibraryIn(cfg, prev, full, store.MusicDirs(cfg), progress, shouldStop, true, true, pickScanLogf(logf))
}

// ScanLibraryInDeferred 是局部扫描的延迟封面提交版本。
func ScanLibraryInDeferred(cfg Obj, prev *model.Library, full bool, roots []string, progress ProgressFunc, shouldStop func() bool, logf ...func(level, msg string)) ScanResult {
	return scanLibraryIn(cfg, prev, full, roots, progress, shouldStop, true, false, pickScanLogf(logf))
}
