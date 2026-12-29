package provider

// 各外部平台的固定入口。集中在一处，是为了让 Referer、Origin、接口路径和多入口
// 候选共用同一份主机名，避免同一个域名在多个平台文件里各写一遍。
//
// 下列域名一律导出：上层包（albummeta 等）的单测要把它指到本地测试服务器，
// 才能在不联网的前提下覆盖真实解析分支。
import (
	"time"
)

const (
	QQWebBase = "https://y.qq.com"

	// 项目自身地址（GitHub 仅托管源码与问题反馈；安装与更新走飞牛应用中心）。
	ProjectURL = "https://github.com/fanyan1026/MusicLibDoc"
)

// 下列入口是变量而非常量：单测需要把它们指到本地测试服务器。
var (
	NeteaseWebBase    = "https://music.163.com"
	QQAlbumInfoURL    = "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg"
	LRCLIBAPIBase     = "https://lrclib.net/api/"
	MusicBrainzWSBase = "https://musicbrainz.org/ws/2"
)

// NeteaseHosts 是网易云的候选入口。导出为变量而不是私有常量，是为了让
// 上层包（如 albummeta）的单测也能把它指到本地测试服务器，验证解析分支。
var NeteaseHosts = []string{NeteaseWebBase, "https://interface.music.163.com",
	"https://interface3.music.163.com"}

// 设置页「网络连通性」的探测目标（host:port）。与接口域名放在一起，
// 换域名时只改一处，不会出现「探测目标通了但接口域名已经换掉」的错判。
// QQ 的探测特意用 u.y.qq.com：设置页想验的是接口主机，不是网页主机 y.qq.com。
const (
	NetProbeLRCLIB  = "lrclib.net:443"
	NetProbeNetease = "music.163.com:443"
	NetProbeQQ      = "u.y.qq.com:443"
	NetProbeKugou   = "mobilecdn.kugou.com:443"
	NetProbeKuwo    = "search.kuwo.cn:443"
)

// AlbumNetTimeout 是单张专辑详情抓取的**总预算**（不是单次请求超时）：网易云有
// 三档路径 × 三个 CDN，逐档重试叠加后可能拖十几分钟，所以按专辑封顶。
// 缓存策略（成功 12 小时 / 失败 10 分钟）在 albummeta，不在这里。
const AlbumNetTimeout = 20 * time.Second

// CookieHealth 是一份 Cookie 登录态体检结果。Message 是中文兜底，
// Code/Params 供前端按 @api/<code> 本地化（昵称、ID 等动态值只放 Params）。
type CookieHealth struct {
	State   string
	Code    string
	Params  map[string]any
	Message string
}
