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

// 候选里记录的来源展示名。这是写进元数据与配置的「数据」，不是注释：
// 前端展示、候选去重、按源取正文都靠它，改动等于改了对外契约。
const (
	LabelNetease = "网易云"
	LabelQQ      = "QQ音乐"
	LabelLRCLIB  = "LRCLIB"
)

// Source 是一个平台的完整能力描述。任一回调都可以留空，表示该平台没有这项能力：
//   - Lyric 为空：正文已随候选带回（如 LRCLIB 的 syncedLyrics），不必再发一次请求
//   - Cover 为空：平台不提供专辑封面
//   - Health 为空：平台没有 Cookie 登录态可查
type Source struct {
	Name   string                                          // 配置键与 Cookie 键：netease / qq / lrclib
	Label  string                                          // 候选 Source 字段：网易云 / QQ音乐 / LRCLIB
	On     func(cfg Obj) bool                              // 是否启用（配置里的平台开关）
	Search func(cfg Obj, track Obj, limit int) []Candidate // 检索候选，不带正文
	Lyric  func(cfg Obj, id string) (string, error)        // 按 id 取正文
	Cover  func(cfg Obj, albumID string) string            // 专辑封面地址，取不到返回空串
	Health func(cfg Obj, cookie string) CookieHealth       // Cookie 登录态体检
}

// sources 是全部在线源，顺序即检索顺序。
var sources = []*Source{neteaseSource, qqSource, lrclibSource}

// sourceByLabel 按候选里的展示名反查平台，找不到返回 nil。
func sourceByLabel(label string) *Source {
	for _, s := range sources {
		if s.Label == label {
			return s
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
func CookieHealthFor(cfg Obj, name, cookie string) (CookieHealth, bool) {
	src := sourceByName(name)
	if src == nil || src.Health == nil {
		return CookieHealth{}, false
	}
	return src.Health(cfg, cookie), true
}
