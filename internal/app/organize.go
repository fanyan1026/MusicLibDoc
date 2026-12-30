package app

// 整理域的命令/规则：路径边界、入库命中判断与执行结果格式化。
// HTTP 仍负责预览/批量请求的解析和 ACL，文件规划与执行在 internal/organize。

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (s *IntakeService) TagTarget(p string) bool { return intakeTagTarget(p) }

func intakeTagTarget(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return false
	}
	cfg := store.LoadConfigSnapshot()
	roots := intakeLibraryRoots(cfg)
	policy := cfg.RootPolicyForRoots(roots)
	if !intakeLooseLibraryPath(clean, policy) {
		return false
	}
	led, err := intake.Default()
	if err != nil {
		return false
	}
	for _, e := range led.List(0, "", "") {
		if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
			continue
		}
		if !intakeLooseLibraryPath(e.Dst, policy) {
			continue
		}
		if strings.EqualFold(filepath.Clean(e.Dst), clean) {
			return true
		}
	}
	return false
}

// OrganizePreviewItem 是整理预览单条规划的有序视图，JSON 字段名沿用旧协议。
type OrganizePreviewItem struct {
	Src           string   `json:"src"`
	Dst           string   `json:"dst"`
	Dir           string   `json:"dir"`
	Name          string   `json:"name"`
	Ext           string   `json:"ext"`
	Conflict      string   `json:"conflict"`
	Verdict       string   `json:"verdict"`
	Reason        string   `json:"reason"`
	Quality       int      `json:"quality"`
	TargetQuality int      `json:"target_quality"`
	Title         string   `json:"title"`
	Artist        string   `json:"artist"`
	AlbumArtist   string   `json:"album_artist"`
	Album         string   `json:"album"`
	Track         string   `json:"track"`
	Disc          string   `json:"disc"`
	Year          string   `json:"year"`
	Category      string   `json:"category"`
	Size          int64    `json:"size"`
	Duration      float64  `json:"duration"`
	Notes         []string `json:"notes"`
	DirHint       string   `json:"dir_hint"`
	Reused        string   `json:"reused"`
	Blocked       bool     `json:"blocked"`
	ReadErrorCode string   `json:"read_error_code,omitempty"`
	ReadError     string   `json:"read_error,omitempty"`
	Lyric         string   `json:"lyric"`
	Cover         string   `json:"cover"`
	Warn          bool     `json:"warn"`
}

// OrganizePreviewSummaryView 是整理预览汇总，inbox_total/limit 记录截断前的总量。
type OrganizePreviewSummaryView struct {
	Total      int  `json:"total"`
	Ready      int  `json:"ready"`
	Warned     int  `json:"warned"`
	Conflicts  int  `json:"conflicts"`
	Uncertain  int  `json:"uncertain"`
	InboxTotal int  `json:"inbox_total"`
	Limit      int  `json:"limit"`
	Truncated  bool `json:"truncated"`
}

// OrganizeStyleView 是命名风格接口的有序结果；Detected 仅在能反推时出现。
type OrganizeStyleView struct {
	Presets  []organize.TemplatePreset `json:"presets"`
	Root     string                    `json:"root"`
	Tracks   int                       `json:"tracks"`
	Detected *organize.StyleGuess      `json:"detected,omitempty"`
}

// PreviewItems 把整理规划投影成预览条目；allowed 负责逐曲目 ACL。
// 路径级 ACL 留在 HTTP 层，但字段映射、空随行文件和警告判定属于应用层。
func (s *OrganizeService) PreviewItems(items []organize.Item, allowed func(string) bool) []OrganizePreviewItem {
	return organizePreviewItems(items, allowed)
}

func organizePreviewItems(items []organize.Item, allowed func(string) bool) []OrganizePreviewItem {
	out := make([]OrganizePreviewItem, 0, len(items))
	for _, it := range items {
		if it.Src != "" && allowed != nil && !allowed(it.Src) {
			continue
		}
		lyric, cover := "", ""
		if it.Lyric != "" {
			lyric = filepath.Base(it.Lyric)
		}
		if it.Cover != "" {
			cover = filepath.Base(it.Cover)
		}
		out = append(out, OrganizePreviewItem{
			Src: it.Src, Dst: it.Dst, Dir: it.DstDir, Name: it.DstName,
			Ext: it.Ext, Conflict: it.Conflict, Verdict: it.Verdict,
			Reason: it.Reason, Quality: it.Quality, TargetQuality: it.TargetQuality,
			Title: it.Title, Artist: it.Artist, AlbumArtist: it.AlbumArtist, Album: it.Album,
			Track: it.Track, Disc: it.Disc, Year: it.Year,
			Category: it.Category, Size: it.Size, Duration: it.Duration,
			Notes: it.Notes, DirHint: it.DirHint, Reused: it.ReusedDir,
			Blocked: it.Blocked, ReadErrorCode: it.ReadErrorCode, ReadError: it.ReadError,
			Lyric: lyric, Cover: cover,
			Warn: it.Conflict == "" && (len(it.Notes) > 0 || it.DirHint != ""),
		})
	}
	return out
}

// PreviewSummary 生成预览汇总；inbox_total/limit 记录截断前的总量。
func (s *OrganizeService) PreviewSummary(res *organize.CollectResult) OrganizePreviewSummaryView {
	return organizePreviewSummary(res)
}

func organizePreviewSummary(res *organize.CollectResult) OrganizePreviewSummaryView {
	summary := organize.Summarize(res.Items)
	return OrganizePreviewSummaryView{
		Total: summary.Total, Ready: summary.Ready, Warned: summary.Warned,
		Conflicts: summary.Conflicts, Uncertain: summary.Uncertain,
		InboxTotal: res.Total, Limit: res.Limit, Truncated: res.Truncated(),
	}
}

// Style 读取当前整理配置，按库内曲目路径反推命名风格。
func (s *OrganizeService) Style() OrganizeStyleView {
	return organizeStyle()
}

func organizeStyle() OrganizeStyleView {
	root := ""
	if cfg := store.LoadConfigSnapshot(); cfg != nil {
		root = strings.TrimSpace(cfg.Organize.Root)
	}
	var paths []string
	store.DbRead(func(lib *model.Library) {
		paths = make([]string, 0, len(lib.Tracks))
		for _, t := range lib.Tracks {
			if p := strings.TrimSpace(t.Path); p != "" {
				paths = append(paths, p)
			}
		}
	})
	out := OrganizeStyleView{Presets: organize.Presets(), Root: root, Tracks: len(paths)}
	if g, ok := organize.DetectTemplate(paths, root); ok {
		out.Detected = &g
	}
	return out
}
