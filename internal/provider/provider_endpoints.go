package provider

// 各外部平台的固定入口。集中在一处，是为了让 Referer、Origin、接口路径和多入口
// 候选共用同一份主机名，避免同一个域名在多个平台文件里各写一遍。
//
// 下列域名一律导出：上层包（albummeta 等）的单测要把它指到本地测试服务器，
// 才能在不联网的前提下覆盖真实解析分支。
const (
	QQWebBase         = "https://y.qq.com"
	MusicBrainzWSBase = "https://musicbrainz.org/ws/2"

	// 项目自身地址，以及 GitHub Release 更新检查入口。
	ProjectURL             = "https://github.com/fanyan1026/MusicLibDoc"
	GitHubReleaseLatestURL = "https://api.github.com/repos/fanyan1026/MusicLibDoc/releases/latest"
)

// 下列入口是变量而非常量：单测需要把它们指到本地测试服务器。
var (
	NeteaseWebBase = "https://music.163.com"
	QQAlbumInfoURL = "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg"
	LRCLIBAPIBase  = "https://lrclib.net/api/"
)

// NeteaseHosts 是网易云的候选入口。导出为变量而不是私有常量，是为了让
// 上层包（如 albummeta）的单测也能把它指到本地测试服务器，验证解析分支。
var NeteaseHosts = []string{NeteaseWebBase, "https://interface.music.163.com",
	"https://interface3.music.163.com"}

// CookieHealth 是一份 Cookie 登录态体检结果。Message 是中文兜底，
// Code/Params 供前端按 @api/<code> 本地化（昵称、ID 等动态值只放 Params）。
type CookieHealth struct {
	State   string
	Code    string
	Params  Obj
	Message string
}
