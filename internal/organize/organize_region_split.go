package organize

// 地区层细分：性别/组合层规则、目录形状探测与目标子目录。
import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/seed"
)

// RegionSplit 是细分层的三个目录名；留空表示该档不分（例如只分男女、不单列组合）。
type RegionSplit struct {
	Male   string
	Female string
	Group  string
}

// 细分层的三种用法：自动跟库、一直细分、关掉。
const (
	SplitAuto = "auto"
	SplitOn   = "on"
	SplitOff  = "off"
)

// SplitShape 记录某个分类目录下「已有专辑」的层数分布。
type SplitShape struct {
	Flat int // 分类/艺人/专辑
	Deep int // 分类/…/艺人/专辑（艺人上面还有一层）
}

// DetectSplitShape 统计库里每个分类实际用了几层。
//
// 判断和 scanArtistRegionsFrom 一致：直接放音频的目录是专辑，父是艺人，
// 艺人之上直到分类层之间的层就是「细分层」。不认名字、只数层数，
// 所以库里叫「男声 / 女声 / 乐队」也照样认得出来。
func DetectSplitShape(root string, rules []CategoryRule, albumDirs []string) map[string]SplitShape {
	out := map[string]SplitShape{}
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." || len(albumDirs) == 0 {
		return out
	}
	catOf := map[string]string{}
	for _, r := range rules {
		if d := strings.TrimSpace(r.Dir); d != "" {
			catOf[normDirName(d)] = r.Dir
		}
	}
	if len(catOf) == 0 {
		return out
	}
	for _, albumDir := range albumDirs {
		albumDir = filepath.Clean(albumDir)
		if !withinRoot(albumDir, root) {
			continue
		}
		artistDir := filepath.Dir(albumDir)
		if _, isCat := catOf[normDirName(filepath.Base(artistDir))]; isCat || artistDir == root {
			artistDir = albumDir
		}
		// 往上找分类层，同时数中间隔了几层。
		catName, middle := "", 0
		p := filepath.Dir(artistDir)
		for withinRoot(p, root) || p == root {
			if c, ok := catOf[normDirName(filepath.Base(p))]; ok {
				catName = c
				break
			}
			middle++
			if p == root {
				break
			}
			p = filepath.Dir(p)
		}
		if catName == "" {
			continue
		}
		sh := out[catName]
		if middle > 0 {
			sh.Deep++
		} else {
			sh.Flat++
		}
		out[catName] = sh
	}
	return out
}

// SplitWanted 决定某个分类要不要落细分层。
//
// auto 下只在「库里多数已有专辑已经细分」时才细分：一半以上的专辑是四层，
// 说明这个分类本来就那么组织。库里一条细分痕迹都没有（全新库、平三层库）
// 就保持平——不会因为默认值悄悄多造一层目录。
func SplitWanted(mode string, sp RegionSplit, cat string, shape map[string]SplitShape) bool {
	if mode == SplitOff || cat == "" {
		return false
	}
	if sp.Male == "" && sp.Female == "" && sp.Group == "" {
		return false
	}
	if mode == SplitOn {
		return true
	}
	sh := shape[cat]
	return sh.Deep > 0 && sh.Deep >= sh.Flat
}

// SubDirForEntry 按 type/gender 选细分目录名。
//
// Group 优先：乐团/组合没有性别意义，MusicBrainz 也不会给 Group 填 gender。
// 性别只认 male / female；non-binary / agender / 空值一律不细分——
// 宁可少一层目录，也不要凭猜测造出一个不存在的档。
func SubDirForEntry(e seed.RegionEntry, sp RegionSplit) string {
	if strings.EqualFold(strings.TrimSpace(e.Type), "Group") {
		return sp.Group
	}
	switch strings.ToLower(strings.TrimSpace(e.Gender)) {
	case "male":
		return sp.Male
	case "female":
		return sp.Female
	}
	return ""
}

// JoinCategory 把地区层和细分层拼成「华语/女歌手」。
// 渲染模板时值里的 / 会被拆成两层目录，所以用户模板不用改。
func JoinCategory(cat, sub string) string {
	cat = strings.TrimSpace(cat)
	if cat == "" {
		return ""
	}
	if sub = strings.TrimSpace(sub); sub == "" {
		return cat
	}
	return cat + "/" + sub
}
