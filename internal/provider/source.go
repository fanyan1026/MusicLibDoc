package provider

// 在线歌词源：LRCLIB / 网易云 / QQ 音乐（等值移植 1.8.38 的 core/providers.py）
//
// 与老版一致的关键点：
//   - 国内优先：网易云 → QQ → LRCLIB（LRCLIB 是境外服务，慢且易限流，放最后兜底）
//   - 候选取回时不带正文，正文按需 fetch_lyric（省请求、少触发风控）
//   - 打分公式 score_candidate：标题 .55 / 艺人 .27 / 时长 .18，含语言版惩罚
//   - 检索用「短名 + 文件名完整名」两档，混音/语言版本靠完整名才捞得回来
//   - 本地繁体元数据保留原文检索，并补充简体关键词；候选评分统一繁简
//   - 按 (source,id) 去重、按分数降序
//
// 平台的组织方式：一个平台一个文件，文件末尾用 xxxSource 把自己的能力挂到
// 下面这张表上。新增平台 = 新增 provider_<平台>.go + 注册表加一行，检索、
// 取正文、封面地址、Cookie 体检、配置开关都不必再改。表里的顺序就是实际
// 检索顺序（先国内、后兜底）。接口只收发普通数据（Obj / Candidate / 字符串），
// 不暴露包内状态，将来要换成外部进程或 WASM 实现时只需要替换实现本身。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 候选里记录的来源展示名。这是写进元数据与配置的「数据」，不是注释：
// 前端展示、候选去重、按源取正文都靠它，改动等于改了对外契约。
const (
	LabelNetease = "网易云"
	LabelQQ      = "QQ音乐"
	LabelLRCLIB  = "LRCLIB"
	LabelKuwo    = "酷我音乐"
	LabelKugou   = "酷狗音乐"
)

// Source 是一个平台的完整能力描述。任一回调都可以留空，表示该平台没有这项能力：
//   - Lyric 为空：正文已随候选带回（如 LRCLIB 的 syncedLyrics），不必再发一次请求
//   - Cover 为空：平台不提供专辑封面
//   - Health 为空：平台没有 Cookie 登录态可查
//   - AlbumSearch / AlbumDetail / ArtistAlbums 为空：该平台没有专辑级接口
//     （网易云没有「按歌手取专辑列表」的专用接口，ArtistAlbums 留空，歌手专辑走
//     通用 AlbumSearch 检索）。这三项只发请求、返回原始结构，查询词归一与缓存
//     统一留在 albummeta，避免每个平台各写一套缓存策略。
type Source struct {
	Name         string                                                       // 配置键：netease / qq / lrclib
	Label        string                                                       // 候选 Source 字段：网易云 / QQ音乐 / LRCLIB
	Aliases      []string                                                     // 除 Label 外的其它写法（大小写不敏感反查）
	CookieKey    string                                                       // 配置 cookies 下的键；空 = 不需要 Cookie
	CookieHint   string                                                       // 设置页输入框的占位示例（只展示，不当真解析）
	NeedsContact bool                                                         // 需要用户填联系邮箱（LRCLIB 匿名限流严）
	Priority     float64                                                      // 歌词候选择优权重（越大越优先），由 provider 注册给 core
	PrimaryAlbum bool                                                         // 主专辑平台：专辑记录缺 source 时按它回落
	OptIn        bool                                                         // 缺键即关的新平台：老配置不主动开启，全新默认配置仍为 true
	On           func(cfg *Runtime) bool                                      // 是否启用（配置里的平台开关）
	Search       func(cfg *Runtime, track model.Track, limit int) []Candidate // 检索候选，不带正文
	Lyric        func(cfg *Runtime, id string) (string, error)                // 按 id 取正文
	// LyricTrans 与 Lyric 相同，但额外回传「是否合入了平台官方译文」。
	// 只有提供双语的平台（网易云 tlyric、QQ trans）实现它，其它平台留空。
	LyricTrans func(cfg *Runtime, id string) (string, bool, error)
	Cover      func(cfg *Runtime, albumID string) string      // 专辑封面地址，取不到返回空串
	Health     func(cfg *Runtime, cookie string) CookieHealth // Cookie 登录态体检
	// Advice 是「平台自述的配置建议」：返回 state/文案/文案码，状态页直接展示。
	// 放在平台文件里，状态页就不必再写「if 是 LRCLIB 就提醒填邮箱」这类分支。
	Advice func(cfg *Runtime) (state, msg, code string)

	// AlbumSearch 按「歌手 + 专辑名线索」检索专辑。查询词归一（剥年份/码率噪音、
	// 数字转阿拉伯）由各平台自己保证，缓存统一由 albummeta 管；hint 为空表示只按歌手。
	AlbumSearch func(cfg *Runtime, artist, hint string, limit int) []core.AlbumItem

	AlbumDetail  func(cfg *Runtime, albumID string) *core.AlbumDetail          // 专辑详情（无缓存）
	ArtistAlbums func(cfg *Runtime, artist string, limit int) []core.AlbumItem // 歌手专辑列表（limit<=0 用平台默认）
}

// Capabilities 是一个平台「有没有这项能力」的机器可读描述。上层判断平台差异时
// 只看这里，不要再写 if 平台名：新增平台要么把能力挂上，要么留空表示不支持，
// 上层的降级路径都是现成的。
type Capabilities struct {
	Lyric        bool // 能按 id 取歌词正文（为空表示正文已随候选带回）
	Cover        bool // 有专辑封面地址
	Album        bool // 有专辑检索与详情
	ArtistAlbums bool // 有按歌手取专辑列表的专用接口（网易云没有）
	Health       bool // 能查 Cookie 登录态（要同时有 CookieKey）
	NeedsContact bool // 需要用户填联系邮箱才能稳定使用
}

// Caps 汇总该平台的能力标志。
func (s *Source) Caps() Capabilities {
	return Capabilities{
		Lyric:        s.Lyric != nil,
		Cover:        s.Cover != nil,
		Album:        s.AlbumSearch != nil && s.AlbumDetail != nil,
		ArtistAlbums: s.ArtistAlbums != nil,
		Health:       s.Health != nil && s.CookieKey != "",
		NeedsContact: s.NeedsContact,
	}
}

// Obj 里给前端的键，集中在这里，避免各处手写字符串。
const (
	capKeyLyric        = "lyric"
	capKeyCover        = "cover"
	capKeyAlbum        = "album"
	capKeyArtistAlbums = "artist_albums"
	capKeyHealth       = "health"
	capKeyNeedsContact = "needs_contact"
)

// ListSources 把注册表导成前端可直接渲染的数据：平台展示名、开关状态、Cookie 键、
// 能力标志与别名。前端据此渲染平台开关 / Cookie 输入框 / 状态列表，新增平台时
// 页面自动多出一行，不需要再改前端文案表或后端 if。
func ListSources(cfg *Runtime) []map[string]any {
	out := make([]map[string]any, 0, len(sources))
	for _, s := range sources {
		caps := s.Caps()
		on := true
		if s.On != nil && cfg != nil {
			on = s.On(cfg)
		}
		out = append(out, map[string]any{
			"name": s.Name, "label": s.Label, "aliases": s.Aliases,
			"cookie_key": s.CookieKey, "cookie_hint": s.CookieHint, "enabled": on,
			"caps": map[string]any{
				capKeyLyric:        caps.Lyric,
				capKeyCover:        caps.Cover,
				capKeyAlbum:        caps.Album,
				capKeyArtistAlbums: caps.ArtistAlbums,
				capKeyHealth:       caps.Health,
				capKeyNeedsContact: caps.NeedsContact,
			},
		})
	}
	return out
}

// sources 是全部在线源，顺序即检索顺序。
var sources = []*Source{neteaseSource, qqSource, kuwoSource, kugouSource, lrclibSource}

// PrimaryAlbumLabel 返回主专辑平台的展示名；注册表里没标就返回空串，调用方
// 自行处理（避免硬编码某个平台名）。
func PrimaryAlbumLabel() string {
	for _, s := range sources {
		if s.PrimaryAlbum {
			return s.Label
		}
	}
	return ""
}

// init 把平台自述的权重推给 core 的打分表：core 不能 import provider（会成环），
// 所以由 provider 单向注册。新增平台只改平台文件，打分权重跟着 Source 走。
func init() {
	for _, s := range sources {
		if s.Priority != 0 {
			core.RegisterSourcePriority(s.Label, s.Priority)
		}
	}
}

// sourceByLabel 按候选里的展示名反查平台，找不到返回 nil。
func sourceByLabel(label string) *Source {
	for _, s := range sources {
		if s.Label == label {
			return s
		}
	}
	return nil
}

// SourceByLabel 按展示名（网易云 / QQ音乐 / LRCLIB）反查平台，找不到返回 nil。
// 专辑级调用方手里只有 AlbumItem.Source 这种展示名字符串，靠它转成平台对象，
// 这样新增平台时调用方不必再写 if/else 分支。
func SourceByLabel(label string) *Source { return sourceByLabel(label) }

// Sources 返回注册表里的全部平台（顺序即检索顺序）。只读用途：上层要遍历平台
// 渲染状态、体检 Cookie、拼缓存键时用它，不要各自再写一份平台清单。
func Sources() []*Source { return sources }

// Names 返回全部平台的配置键（顺序即检索顺序）。配置层只需要「有哪些键」，
// 拿不到 Source 指针的地方（如 store 的默认值、缓存键）用这个。
func Names() []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		out = append(out, s.Name)
	}
	return out
}

// OptInKeys 返回「缺键即关」平台的配置键。老配置缺失这些键时不能被
// MergeObj 用默认 true 静默开启；全新默认配置仍由注册表生成全部 true。
func OptInKeys() []string {
	var out []string
	for _, s := range sources {
		if s.OptIn {
			out = append(out, s.Name)
		}
	}
	return out
}

// CookieKeys 返回需要 Cookie 的平台配置键（CookieKey 为空的平台不算）。
func CookieKeys() []string {
	var out []string
	for _, s := range sources {
		if s.CookieKey != "" {
			out = append(out, s.CookieKey)
		}
	}
	return out
}

// SourceByAny 按 name / label / 别名任意一种写法反查平台，大小写与首尾空格不敏感。
// 前端把平台标识、旧配置里的展示名、用户输入的平台名传过来时统一走这里。
func SourceByAny(v string) *Source {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return nil
	}
	for _, s := range sources {
		if strings.ToLower(s.Name) == v || strings.ToLower(s.Label) == v {
			return s
		}
		for _, a := range s.Aliases {
			if strings.ToLower(strings.TrimSpace(a)) == v {
				return s
			}
		}
	}
	return nil
}

// sourceByName 按内部代号（也是配置键、Cookie 键）反查平台，找不到返回 nil。
func sourceByName(name string) *Source {
	if name == "" {
		return nil
	}
	for _, s := range sources {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// CookieHealthFor 按内部代号调用该平台自己的体检实现。第二个返回值表示这个
// 平台是否具备体检能力（LRCLIB 没有 Cookie，返回 false），让调用方能区分
// 「没有这项能力」与「有这项能力、体检也通过了」。
func CookieHealthFor(cfg *Runtime, name, cookie string) (CookieHealth, bool) {
	src := sourceByName(name)
	if src == nil || src.Health == nil {
		return CookieHealth{}, false
	}
	return src.Health(cfg, cookie), true
}
