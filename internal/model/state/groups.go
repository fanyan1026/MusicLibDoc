package state

// 以下结构按字段所有权分组，由 model.Track 匿名嵌入保持字段选择器与历史聚合形状。
// 分组只表达物理归属与生命周期，不新增并行模型或二次转型层。

// Display 是专辑/歌手解析与展示派生字段。
type Display struct {
	AlbumName        string
	AlbumDisplay     string
	AlbumArtistTag   string
	AlbumArtistKind  string
	AlbumArtistShare float64
	IsSingle         bool
	ArtistMain       string
	ArtistRaw        string
	ArtistFeat       []string
	ArtistKind       string
	DirArtist        string
	DirAlbum         string
	DirAlbumRaw      string
	DiscDir          string
}

// Scan 是扫描、问题与操作戳状态。
type Scan struct {
	Sig          any
	Rules        string
	Reused       bool
	Status       string
	Issues       []Issue
	IssueCount   int
	FixedActions []any
	EditedAt     int64
	FlagsAt      int64
	PrevID       string
}

// Review 是歌词、比对与联网复核状态。
type Review struct {
	LrcTrans          bool
	LrcFP             string
	LrcWriteError     string
	LyricReview       string
	LyricReviewCode   string
	LyricReviewParams *LyricReviewParams
	Compare           *Compare
	Verify            *Verify
}

// ManualFlags 是人工标记的兼容布尔位与结构化 Manual 对象。
type ManualFlags struct {
	Instrumental     bool
	InstrumentalBy   string
	Manual           bool
	Perfect          bool
	PerfectNote      string
	ManualState      *Manual
	NotBilingual     bool
	NotBilingualNote string
}

// Auto 是自动刮削基线状态。
type Auto struct {
	AutoSig    string
	AutoAt     int64
	AutoTry    int
	AutoTrySig string
}

// Cover 是文件标签与封面缓存中由封面链路维护的字段。
type Cover struct {
	CoverEmbeddedPath string
	CoverHash         string
	CoverEmbedded     any
}

// LosslessState 是无损检测结论。
type LosslessState struct {
	Lossless *Lossless
}
