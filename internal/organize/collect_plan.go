// Package organize 实现待整理曲目的规划、校验与落位执行。
package organize

// 扫盘规划：读配置、遍历待整理目录、逐首算目标路径（只读，不落位）。
// 与 execute.go 的落位阶段分开：预览和任务共用这一份规划结果。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// collectRun 是一次扫盘规划的执行状态：结果、父目录列表缓存与批内去重表。
type collectRun struct {
	res *CollectResult
	// inboxReal/rootReal 是 ResolveWalkRoot 后的真实路径；字面配置可能经软链、
	// junction 或 Windows 大小写别名指向同一位置，嵌套判断必须用真实路径兜底。
	inboxReal string
	rootReal  string
	// dirEntries 缓存每个目录下的子目录名：500 首通常只落在十几个艺人目录里。
	dirEntries map[string][]string
	// seen 记录本批已经规划出的目标路径，用来判批内重名。
	seen map[string]bool
	// caseFold 表示目标库所在文件系统大小写不敏感，批内重名键按折叠口径比较；
	// 大小写敏感文件系统上 Song.flac 与 song.flac 是两个目标，不能误判重复。
	caseFold bool
	reuseDir bool
	allowed  func(string) bool
}

type collectInputs struct {
	inbox, root, tpl, overwrite string
	inboxReal, rootReal         string
}

// prepareCollectInputs 读取并校验待整理目录/目标库/模板/冲突策略，再解析真实根路径。
func prepareCollectInputs(cfg Config) (collectInputs, error) {
	in := collectInputs{
		inbox:     strings.TrimSpace(cfg.Inbox),
		root:      strings.TrimSpace(cfg.Root),
		tpl:       strings.TrimSpace(cfg.Template),
		overwrite: strings.ToLower(strings.TrimSpace(cfg.Overwrite)),
	}
	if in.overwrite == "" {
		in.overwrite = "quality"
	}
	if in.tpl == "" {
		in.tpl = DefaultTemplate
	}
	if in.inbox == "" || in.root == "" || !store.ValidMusicDir(in.inbox) || !store.ValidMusicDir(in.root) {
		return collectInputs{}, ErrBadConfig
	}
	var err error
	if in.inboxReal, err = store.ResolveWalkRoot(in.inbox); err != nil {
		return collectInputs{}, ErrBadConfig
	}
	if in.rootReal, err = store.ResolveWalkRoot(in.root); err != nil {
		return collectInputs{}, ErrBadConfig
	}
	return in, nil
}

// Collect 遍历待整理目录、逐首规划目标路径。全程只读。
func Collect(cfg Config, limit int) (*CollectResult, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	in, err := prepareCollectInputs(cfg)
	if err != nil {
		return nil, err
	}
	inbox, root, tpl, overwrite := in.inbox, in.root, in.tpl, in.overwrite
	inboxReal, rootReal := in.inboxReal, in.rootReal
	rc := cfg.Regions

	c := &collectRun{
		dirEntries: map[string][]string{}, seen: map[string]bool{}, allowed: cfg.Allowed,
		inboxReal: inboxReal, rootReal: rootReal, caseFold: caseInsensitiveFS(rootReal),
	}
	c.res = &CollectResult{
		Inbox: inbox, Root: root, Template: tpl, Overwrite: overwrite, Limit: limit,
		Rule: Rule{
			Template: tpl,
			Root:     root,
			Inbox:    inbox,
			// 与地区层共用一套规则：内置华语/日韩/欧美/其它兜底、目录改名都在里面，
			// 不能只 ParseCategoryRules，否则配置里少写几类就没有兜底了。
			Categories: rc.Categories,
			Overwrite:  overwrite,
		},
	}
	// 待整理放在音乐库内部会很自然，但扫描会先把这些文件收进库（标签可能全空），
	// 整理完的目录又会被 watcher 当成外部新增。这里只提示，不阻止。
	if insideDir(root, inbox) || insideDir(rootReal, inboxReal) {
		c.res.Warnings = append(c.res.Warnings,
			"「待整理」目录在目标音乐库内部：扫描会先把这里的文件当成正式曲目收录，建议放到音乐库之外")
	} else if insideDir(inbox, root) || insideDir(inboxReal, rootReal) {
		c.res.Warnings = append(c.res.Warnings,
			"「目标音乐库」目录在「待整理」目录内部：将忽略目标库内的文件，建议把待整理目录移到音乐库之外")
	}
	// 复用已有专辑目录：库里已经有「2005 - 十一月的萧邦」，模板算出
	// 「十一月的萧邦」（缺年份）时，落进已有目录而不是新建兄弟目录。
	// 这是「适配各种库格式」的关键一环——模板可以换，存量库的风格不该被拆碎。
	c.reuseDir = cfg.ReuseAlbumDir
	// 从库里已有的目录反推「艺人 → 分类」，再用地区缓存补新艺人、按库形状
	// 决定细分层：整理落位必须沿用库里已有的结构，不能各算各的。
	EnrichRuleRegions(rc, &c.res.Rule)

	files, err := c.collectFiles(limit)
	if err != nil {
		return nil, err
	}
	c.res.Items = make([]Item, 0, len(files))
	for _, p := range files {
		c.res.Items = append(c.res.Items, c.planOne(p))
	}
	return c.res, nil
}

// collectFiles 收全量 → 剔除被 .cue 指向的整轨 → 再按 limit 截断。
// 先收全量再过滤：如果先按 limit 截前 500 个音频、再过滤 CUE 整轨，候选项
// 全是整轨时这一批会被全部丢掉，后面的普通文件永远轮不到，每次预览都重复
// 处理同一批。过滤后在合格文件里取前 limit 个，总数按合格文件算。
func (c *collectRun) collectFiles(limit int) ([]string, error) {
	files, err := collectAudio(c.res.Inbox)
	if err != nil {
		return nil, err
	}
	// 目标音乐库嵌套在待整理目录内时，不能把已入库的曲目当成待整理源：否则
	// delete_source=true 会移动/拆碎现有曲库。按逻辑路径和真实路径同时排除目标库子树，
	// 覆盖待整理根/目标库经软链、junction 或大小写别名指向同一目录的配置。
	if insideDir(c.res.Inbox, c.res.Root) || insideDir(c.inboxReal, c.rootReal) {
		kept := make([]string, 0, len(files))
		for _, p := range files {
			if !c.fileInRoot(p) {
				kept = append(kept, p)
			}
		}
		files = kept
	}
	// 权限过滤必须在 CUE 整轨剔除和 limit 截断之前：这样 Total、截断标记
	// 和 CUE 跳过数都只统计当前用户可见的文件，不会从汇总或警告里泄露无权目录的数量。
	if c.allowed != nil {
		kept := make([]string, 0, len(files))
		for _, p := range files {
			if c.allowed(p) {
				kept = append(kept, p)
			}
		}
		files = kept
	}
	// 被 .cue 指向的整轨不进整理：它是切分对象，跟着一起入库会让同一张专辑
	// 既有整轨又有分轨。分轨切出来后再走预览，整轨自己就能被跳过。
	kept, skipped := dropCueWholeTracks(files)
	if skipped > 0 {
		c.res.Warnings = append(c.res.Warnings, "跳过 "+strconv.Itoa(skipped)+
			" 首被 .cue 指向的整轨音频（它们是切分对象；切出分轨后再入库）")
	}
	c.res.Total = len(kept)
	if len(kept) > limit {
		kept = kept[:limit]
	}
	return kept, nil
}

// realInboxPath 把 collectAudio 返回的待整理逻辑路径映射回软链根的真实路径。
// 嵌套软链在 collectAudio 中已被跳过，因此文件相对路径可直接拼到 inboxReal。
func (c *collectRun) realInboxPath(p string) string {
	rel, err := filepath.Rel(filepath.Clean(c.res.Inbox), filepath.Clean(p))
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return p
	}
	return filepath.Join(c.inboxReal, rel)
}

// fileInRoot 判断待整理候选是否落在目标音乐库内：逻辑路径和真实路径任一命中都算，
// 避免待整理根与目标库分别配置为同一目录的软链/大小写别名时漏过滤。
func (c *collectRun) fileInRoot(p string) bool {
	if insideDir(c.res.Root, p) {
		return true
	}
	return insideDir(c.rootReal, c.realInboxPath(p))
}

// readDirNames 读目录下的子目录名并缓存。
func (c *collectRun) readDirNames(dir string) []string {
	if v, ok := c.dirEntries[dir]; ok {
		return v
	}
	var names []string
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
	}
	c.dirEntries[dir] = names
	return names
}

// probe 是规划器的「目标是否已有同名文件」判定：先看批内去重表，再 stat；
// 已有文件时带出它的音质分，供覆盖策略比较。
// batchSeenKey 构造批内重名判断键：只有目标文件系统大小写不敏感
// （Windows/SMB/大小写不敏感的挂载）时才折叠大小写，避免把同一个目标
// 算出的两种大小写写法漏判；大小写敏感文件系统按精确路径比较。
func batchSeenKey(p string, caseFold bool) string {
	clean := filepath.Clean(p)
	if caseFold {
		return strings.ToLower(clean)
	}
	return clean
}

func (c *collectRun) seenKey(p string) string {
	return batchSeenKey(p, c.caseFold)
}

func (c *collectRun) probe(dst string) (bool, int) {
	if c.seen[c.seenKey(dst)] {
		// 同批重名：目标还不存在，但已被这一批的另一首占了。
		return true, 0
	}
	st, err := os.Stat(dst)
	if err != nil {
		return probeStatError(err, dst)
	}
	if st.IsDir() {
		// 目标同名路径是目录：执行时 checkTarget 会报 organize_target_is_dir，
		// 规划阶段必须同样视为不可覆盖的冲突，不能预览显示可入库。
		return true, probeTargetDir
	}
	target, err := media.ReadAudio(dst) // #nosec G304 -- dst 由规划器在音乐库根目录下拼出
	if err != nil {
		return true, 0
	}
	return true, QualityScore(target)
}

// probeStatError 区分「目标不存在」「目录被文件占住」和「无法确认目标状态」：
// 权限/IO 错误不能当成不存在放行，ENOTDIR 也要给出与执行阶段一致的目录失败提示。
// Windows 上祖先被普通文件占住时 stat 返回 ErrNotExist，必须向上查祖先确认。
func probeStatError(err error, dst string) (bool, int) {
	if errors.Is(err, syscall.ENOTDIR) {
		return true, probeTargetParentNotDir
	}
	if errors.Is(err, fs.ErrNotExist) {
		if PathBlockedByFile(dst) {
			return true, probeTargetParentNotDir
		}
		return false, 0
	}
	return true, probeTargetUnknown
}

// planOne 规划一首：读标签（失败退回文件名）→ 算目标 → 随行文件 → 复用目录
// → 批内重名 → 同专辑目录提示。
func (c *collectRun) planOne(p string) Item {
	info, rerr := c.loadInfo(p)
	it := PlanFile(info, c.res.Rule, c.probe)
	it.Lyric, it.Cover = SidecarsFor(p)
	if rerr != nil {
		// 读不出标签不等于不能整理：文件名和父目录往往还在。但要区分
		// “扩展名与实际格式不符”和普通读取失败，前端体检不能都显示成缺标签。
		c.markReadError(&it, p, rerr)
	}
	c.reuseAlbumDir(&it)
	c.applyBatchConflict(&it)
	if hint := c.dirHint(it.DstDir); hint != "" {
		it.DirHint = hint
	}
	return it
}

// markReadError 给预览条目标记读取失败类型；扩展名与实际格式不符时给出
// 明确原因并替换“标签缺失”的阻塞文案。
func (c *collectRun) markReadError(it *Item, path string, rerr error) {
	it.ReadError = rerr.Error()
	if actual, bad := media.FormatMismatch(path); bad {
		it.ReadErrorCode = "format_mismatch"
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
		msg := fmt.Sprintf("疑似扩展名与实际格式不符：扩展名 %s，实际内容为 %s（%v）", ext, media.ContainerLabel(actual), rerr)
		it.Notes = append(it.Notes, msg)
		if it.Blocked {
			it.Reason = msg
		}
		return
	}
	it.ReadErrorCode = "read_failed"
	it.Notes = append(it.Notes, "读取标签失败："+rerr.Error())
}

// loadInfo 读音频标签；失败时给一个只有路径/大小/修改时间的占位信息。
func (c *collectRun) loadInfo(p string) (*media.AudioInfo, error) {
	info, err := media.ReadAudio(p)
	if err == nil {
		return info, nil
	}
	info = &media.AudioInfo{Path: p}
	if st, e := os.Stat(p); e == nil {
		info.Size = st.Size()
		info.MTime = st.ModTime().Unix()
	}
	return info, err
}

// reuseAlbumDir 复用库里已有的同专辑目录。只在「能落库」的项上做；已冲突的
// 项保持原有判定，不要因为换目录把冲突藏掉。
func (c *collectRun) reuseAlbumDir(it *Item) {
	if !c.reuseDir || it.Conflict != "" || it.DstDir == "" {
		return
	}
	alt, ok := pickReusedAlbumDir(it.DstDir, c.readDirNames)
	if !ok {
		return
	}
	it.DstDir = filepath.Join(filepath.Dir(it.DstDir), alt)
	it.Dst = filepath.Join(it.DstDir, it.DstName)
	it.ReusedDir = alt
	// 换目录之后的目标要重新查一遍：可能已存在同名文件，
	// 也可能被本批别的文件先占了。
	if c.seen[c.seenKey(it.Dst)] {
		it.Conflict = "dup"
		it.Reason = "同一批里有两首文件算出同一个目标"
		return
	}
	if existed, tq := c.probe(it.Dst); existed {
		applyProbeOutcome(it, tq, c.res.Rule.Overwrite)
	}
}

// applyBatchConflict 判批内重名。必须在 PlanFile 之后判：probe 只能说「存在」，
// 分不清是磁盘上真有还是这一批先算出来的。
func (c *collectRun) applyBatchConflict(it *Item) {
	key := c.seenKey(it.Dst)
	if c.seen[key] && (it.Conflict == "exists" || it.Conflict == "") {
		it.Conflict = "dup"
		it.Reason = "同一批里有两首文件算出同一个目标"
	}
	c.seen[key] = true
}

// dirHint 同专辑但目录名不同时给提示：库里叫「十一月的萧邦」，模板算出
// 「2005 - 十一月的萧邦」。不提示的话，一次整理就把一张专辑拆成两个目录。
func (c *collectRun) dirHint(dstDir string) string {
	if dstDir == "" {
		return ""
	}
	base := filepath.Base(dstDir)
	for _, name := range c.readDirNames(filepath.Dir(dstDir)) {
		if name != base && SameAlbumDir(name, base) {
			return "库里已有同专辑目录「" + name + "」，本次会新建「" + base + "」"
		}
	}
	return ""
}
