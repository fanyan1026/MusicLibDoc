package albummeta

// 专辑名规范化与「平台曲目表逐首比对」（等值移植 1.8.38 的 core/albummeta.py）
//
// 老版口径：
//   - 文件夹名只当线索，clean_album_name 先剥年份/码率/版本噪音；
//   - 候选来自网易云专辑搜索 + QQ 歌手专辑列表（两源都要），同名先归一去重；
//   - 详情抓取预算按「专辑名」分配（同名最多 3 条），避免一批同名 id 吃掉预算；
//   - has_detail / title_hits / title_rate / songs_only_remote / songs_only_local 都按曲目表算；
//   - 名字线索对不上时退到「该歌手全部专辑 × 曲目表重合度」；
//   - 同名 + 同曲目数的版本合并成一条并记下双源。
// 库里存 db["albums"]，旧键 album_meta 自动迁移。

import (
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 结构体定义已下沉到 core（provider 需要同一套类型），这里只留别名以免改引用。
type SongMeta = core.SongMeta
type AlbumDetail = core.AlbumDetail
type AlbumItem = core.AlbumItem

// 曲目读取、按 id 查找、批量保存、人工标记读取、单曲复检与人工标记默认
// 直接走曲库仓储与修复实现；测试可在同包内替换对应变量隔离数据库。
var (
	trackList      = library.Tracks.ListTracks
	trackByID      = library.Tracks.GetTrack
	saveTrackBatch = library.Tracks.SaveTracks
	manualOf       = func(rec model.Track) *model.Manual { return rec.LoadManual() }
	recheckTrack   = fix.RecheckTrack
	applyManual    = func(rec *model.Track, manual, recManual *model.Manual) {
		fix.ApplyManual(rec, manual, recManual)
	}
)

// ScrapeJob 是标签刮削所需的最小任务接口，*Job 在 main 里已实现同名方法。
type ScrapeJob interface {
	Cancelled() bool
	Tick(progress int, msg string)
	Logf(level, msg string)
	LogP(level, msg, code string, params model.NoteParams)
}

var (
	AlbumSearchCache   = map[string]AlbumSearchHit{}
	AlbumSearchCacheMu sync.Mutex
	AlbumDetailCache   = map[string]AlbumDetailHit{}
	AlbumDetailCacheMu sync.Mutex
	artistAlbumsCache  = map[string]artistAlbumsHit{}
	artistAlbumsMu     sync.Mutex
)

type AlbumSearchHit struct {
	At    time.Time
	Items []AlbumItem
}
type AlbumDetailHit struct {
	At  time.Time
	Det *AlbumDetail
}
type artistAlbumsHit struct {
	at    time.Time
	items []AlbumItem
}

// ---------- 名字归一 ----------
