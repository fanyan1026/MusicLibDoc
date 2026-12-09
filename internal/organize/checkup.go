package organize

// 路径体检：库里每首按**当前标签**重算一次目标路径，和磁盘上的实际位置比。
//
// 为什么需要：入库时算出来的路径只是「那一刻的派生值」。标签是会变的——
// 刮削会把平台元数据写回文件，你在修复页也会手动改标签。标签一变，目录名和
// 文件名就成了旧的。这件事不能靠自动搬来解决（一次模板误配就是整库大迁移），
// 也不能不管（错位会一直堆着）。所以做成：巡检 + 人工确认 + 可撤销的重排。
//
// 体检只读盘、只读标签，不改任何文件。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Drift 是一首「标签说该在 A，实际却在 B」的曲目。
type Drift struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Expected string `json:"expected"`
	Reason   string `json:"reason"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Size     int64  `json:"size"`
}

// CheckResult 是一次体检的产出。
type CheckResult struct {
	Checked int     `json:"checked"`
	Missing int     `json:"missing"`
	Failed  int     `json:"failed"`
	NoRule  int     `json:"no_rule"`
	Drift   []Drift `json:"drift"`
	At      int64   `json:"at"`
}

// RuleFor 从配置取出体检用的规则：只关心 root / 模板 / 分类。
// inbox 不要求存在——体检的对象是已经在库里的曲目。
func RuleFor(cfg core.Obj) (Rule, error) {
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		return Rule{}, ErrBadConfig
	}
	tpl := strings.TrimSpace(core.Str(org["template"]))
	if tpl == "" {
		tpl = DefaultTemplate
	}
	return Rule{
		Template:   tpl,
		Root:       root,
		Inbox:      strings.TrimSpace(core.Str(org["inbox"])),
		Categories: ParseCategoryRules(org["categories"]),
	}, nil
}

// RuleForCatalog 返回整理、体检、重排共用的完整规则：在 RuleFor 之上补
// 艺人地区映射与地区细分层。
//
// 以前只有 Collect 补这两样，体检和重排拿的是残缺规则：分类目录里缺
// 「华语/女歌手」这种地区层，体检把正常曲目全判成漂移，点重排还会把文件
// 搬出地区目录。规则必须由同一个函数产出，三个入口才不会各算各的。
func RuleForCatalog(cfg core.Obj) (Rule, error) {
	r, err := RuleFor(cfg)
	if err != nil {
		return r, err
	}
	EnrichRuleRegions(cfg, &r)
	return r, nil
}

// EnrichRuleRegions 按配置补上 ArtistRegions：先信库里已有的目录，
// 再用「识别歌手地区」的缓存给新艺人补位，最后按库形状决定要不要细分层。
// Collect / CheckPaths / Relayout 都必须调它，否则分类路径会不一致。
func EnrichRuleRegions(cfg core.Obj, r *Rule) {
	if r == nil || len(r.Categories) == 0 || !strings.Contains(r.Template, "{分类}") {
		return
	}
	r.ArtistRegions = scanArtistRegions(r.Root, r.Categories)
	org, _ := cfg["organize"].(core.Obj)
	if len(org) == 0 {
		return
	}
	if m, def, enabled := RegionMapFromConfig(core.Obj{"organize": org}); enabled {
		m, def = AlignRegionMap(r.Root, m, def)
		sp, mode := RegionSplitFromConfig(core.Obj{"organize": org})
		shape := DetectSplitShape(r.Root, r.Categories, libraryAlbumDirs())
		MergeCachedRegions(r.ArtistRegions, LoadRegionCache(), m, def, sp,
			func(cat string) bool { return SplitWanted(mode, sp, cat, shape) })
	}
}

// CheckPaths 遍历曲库，逐首读标签重算路径。onStep 返回 false 表示取消。
func CheckPaths(cfg core.Obj, onStep func(done, total int, name string) bool) (*CheckResult, error) {
	rule, err := RuleForCatalog(cfg)
	if err != nil {
		return nil, err
	}
	var tracks store.Obj
	store.DbRead(func(db core.Obj) {
		tracks = store.DbTracks(db)
	})
	res := &CheckResult{At: nowUnix()}
	// 只把「有路径」的曲目算进进度分母：空路径的记录直接跳过，
	// 否则进度条会按含空记录的总数走，跑完也到不了 100%。
	total := 0
	for _, raw := range tracks {
		if t, ok := raw.(core.Obj); ok && strings.TrimSpace(core.Str(t["path"])) != "" {
			total++
		}
	}

	i := 0
	for id, raw := range tracks {
		t, _ := raw.(core.Obj)
		if t == nil {
			continue
		}
		path := strings.TrimSpace(core.Str(t["path"]))
		if path == "" {
			continue
		}
		i++
		if onStep != nil && !onStep(i, total, filepath.Base(path)) {
			res.At = nowUnix()
			return res, nil
		}
		if _, statErr := os.Stat(path); statErr != nil {
			res.Missing++
			continue
		}

		info, err := media.ReadAudio(path)
		if err != nil {
			res.Failed++
			continue
		}
		it := PlanFile(info, rule, nil)
		if it.Conflict == "unknown" || it.Blocked {
			// 标签不足以算路径（缺专辑/艺人/标题）：这不是错位，是「标签本身要修」。
			res.NoRule++
			continue
		}
		res.Checked++
		if filepath.Clean(it.Dst) == filepath.Clean(path) {
			continue
		}
		res.Drift = append(res.Drift, Drift{
			ID:       id,
			Path:     path,
			Expected: it.Dst,
			Reason:   driftReason(path, it.Dst),
			Title:    it.Title,
			Artist:   it.Artist,
			Album:    it.Album,
			Size:     info.Size,
		})
	}
	return res, nil
}

// driftReason 用一句话说清差在哪：目录层还是文件名层。
func driftReason(actual, expected string) string {
	actual = filepath.Clean(actual)
	expected = filepath.Clean(expected)
	if filepath.Dir(actual) != filepath.Dir(expected) {
		return "目录不同"
	}
	if filepath.Base(actual) != filepath.Base(expected) {
		return "文件名不同"
	}
	return "路径不同"
}

// MoveFile 把文件从 from 搬到 to。
//
// 同盘直接 rename（原子、快）；跨盘才退化成「复制 → 校验大小与可读 → 删源」。
// 目标必须不存在：搬移绝不隐式覆盖，覆盖只走人工显式确认的那条路。
func MoveFile(from, to string) error {
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
		return errors.New("缺少源或目标路径")
	}
	if filepath.Clean(from) == filepath.Clean(to) {
		return nil
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("目标已存在，不能覆盖：%s", filepath.Base(to))
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.Rename(from, to); err == nil {
		store.PreserveOwner(to, from)
		return nil
	}

	// rename 失败：多半是跨盘（EXDEV），也可能是权限。走复制路径能覆盖前者。
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	// 先写同目录的隐藏临时文件（保留音频扩展名，ReadAudio 靠它分派格式），
	// 大小与可读性都校验通过后才改名到最终路径。直接写最终名的话，进程中断
	// 会留下半成品占住位置：下次移动报「目标已存在」，扫描还可能收进残缺文件。
	ext := filepath.Ext(to)
	tmp := filepath.Join(filepath.Dir(to), fmt.Sprintf(".%s.%d.mldmove%s",
		strings.TrimSuffix(filepath.Base(to), ext), time.Now().UnixNano(), ext))
	if err := copyFileWithMode(from, tmp, fi.Mode()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if ti, statErr := os.Stat(tmp); statErr != nil || ti.Size() != fi.Size() {
		_ = os.Remove(tmp)
		return errors.New("跨盘复制后大小不一致")
	}
	if _, err := media.ReadAudio(tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("跨盘复制后读不出音频：%w", err)
	}
	store.PreserveOwner(tmp, from)
	if err := os.Rename(tmp, to); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("校验通过但提交新位置失败：%w", err)
	}
	if err := os.Remove(from); err != nil {
		return fmt.Errorf("已复制到新位置，但删除旧文件失败：%w", err)
	}
	return nil
}

func nowUnix() int64 { return time.Now().Unix() }
