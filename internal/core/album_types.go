package core

// 专辑级检索结果的结构体放在 core，是为了让 provider（一平台一文件）与
// albummeta（聚合与缓存层）共用同一套类型，避免 provider 反向依赖 albummeta。

// SongMeta 是平台返回的单曲最小信息。
type SongMeta struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Duration float64 `json:"duration"`
}

// AlbumDetail 是平台专辑详情：曲目名列表 + 可选曲目元信息 + 碟数。
type AlbumDetail struct {
	Name      string
	Artist    string
	Year      int
	Size      int
	Songs     []string
	SongsMeta []SongMeta
	Discs     int
}

// AlbumItem 是专辑检索/列表里的一行，Source 存平台展示名（网易云 / QQ音乐）。
type AlbumItem struct {
	Source string
	ID     string
	Name   string
	Artist string
	Size   int
	Year   int
}
