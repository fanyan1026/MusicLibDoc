package main

// 专辑名规范化与「平台曲目表逐首比对」（等值移植 1.8.38 的 core/albummeta.py）
//
// 老版口径：
//   - 文件夹名只当线索，clean_album_name 先剥年份/码率/版本噪音；
//   - 候选来自网易云专辑搜索 + QQ 歌手专辑列表（两源都要），同名先归一去重；
//   - 详情抓取预算按「专辑名」分配（同名最多 3 条），避免一批同名 id 吃掉预算；
//   - has_detail / title_hits / title_rate / songs_only_remote / songs_only_local 都按曲目表算；
//   - 名字线索对不上时退到「该歌手全部专辑 × 曲目表重合度」；
//   - 同名 + 同曲目数的版本合并成一条并记下双源。
// 库里存 db["albums"]（与 Python 版同键），旧键 album_meta 自动迁移。

import (
	"sync"
	"time"
)

type SongMeta struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Duration float64 `json:"duration"`
}

type AlbumDetail struct {
	Name      string
	Artist    string
	Year      int
	Size      int
	Songs     []string
	SongsMeta []SongMeta
	Discs     int
}

type AlbumItem struct {
	Source string
	ID     string
	Name   string
	Artist string
	Size   int
	Year   int
}

var (
	albumSearchCache   = map[string]albumSearchHit{}
	albumSearchCacheMu sync.Mutex
	albumDetailCache   = map[string]albumDetailHit{}
	albumDetailCacheMu sync.Mutex
	qqArtistCache      = map[string]qqArtistHit{}
	qqArtistCacheMu    sync.Mutex
)

type albumSearchHit struct {
	at    time.Time
	items []AlbumItem
}
type albumDetailHit struct {
	at  time.Time
	det *AlbumDetail
}
type qqArtistHit struct {
	at    time.Time
	items []AlbumItem
}

// ---------- 名字归一 ----------
