package readmodel

// 曲库/曲目视图的只读类型化模型。
//
// 对齐前端协议：JSON 形状仍由 raw 快照决定（字段名、空字段、类型与旧实现完全一致），
// 类型化字段给 Go 侧读取用；未知字段统一收进 Extra，避免以后扫描层加字段时静默丢失。
// 这些 view 只在 app 读边界产生，调用方按只读使用；写路径仍走 model.Track / store。

import (
	"encoding/json"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// LibraryView 是 /api/library 的只读视图。
type LibraryView struct {
	Albums      []AlbumView
	Artists     []ArtistView
	Orphans     []OrphanView
	OrphanCount int
	Extra       map[string]any
	raw         map[string]any
}

// MarshalJSON 保持原曲库视图的 JSON 协议与键序（encoding/json 的 map 排序）。
func (v LibraryView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

// AlbumView 是专辑视图。访客投影会清空 Dir/Path，管理员投影保留。
type AlbumView struct {
	ID           string
	Name         string
	Artist       string
	ArtistID     string
	ArtistKind   string
	Dir          string
	Path         string
	DirName      string
	Suggest      string
	State        string
	NameSource   string
	PlatformID   string
	Cover        string
	Single       bool
	Manual       bool
	TagLocked    bool
	Ambiguous    bool
	Year         int
	Discs        int
	VersionDiff  float64
	TitleRate    float64
	TitleHits    float64
	VersionCount int
	TracksTotal  int
	SongsTotal   int
	MetaScore    float64
	Stats        AlbumStatsView
	TrackIDs     []string
	MergedIDs    []string
	Tracks       []TrackView
	Extra        map[string]any
	raw          map[string]any
}

func (v AlbumView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

// AlbumStatsView 是专辑统计数字；前端新增但扫描层未建模的字段留在 Extra。
type AlbumStatsView struct {
	Tracks       int
	OK           int
	Bad          int
	Warn         int
	Missing      int
	NoTimeline   int
	Encoding     int
	Timeline     int
	Filename     int
	Tag          int
	Issues       int
	Instrumental int
	Verified     int
	VerifyBad    int
	Info         int
	Extra        map[string]any
}

// ArtistView 是歌手视图。
type ArtistView struct {
	ID         string
	Name       string
	Cover      string
	ArtistKind string
	AlbumCount int
	AlbumIDs   []string
	Albums     []AlbumView
	Stats      ArtistStatsView
	Extra      map[string]any
	raw        map[string]any
}

func (v ArtistView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

// ArtistStatsView 是歌手维度汇总。
type ArtistStatsView struct {
	Albums  int
	Tracks  int
	Missing int
	Issues  int
	Extra   map[string]any
}

// TrackView 是曲目视图行，同时兼容曲库视图行与 /api/tracks 的完整曲目记录。
// 访客投影会清空 Path/LrcPath/AlbumDir/CoverEmbeddedPath，并从 raw 里删掉这些键。
type TrackView struct {
	ID                string
	Path              string
	Rel               string
	Name              string
	Title             string
	Artist            string
	ArtistRaw         string
	ArtistFeat        string
	ArtistID          string
	Album             string
	AlbumName         string
	AlbumArtist       string
	AlbumArtistTag    string
	AlbumID           string
	AlbumDir          string
	CoverEmbeddedPath string
	TrackNo           string
	Disc              string
	Year              any
	Duration          float64
	LrcPath           string
	LrcName           string
	LrcEncoding       string
	LrcLines          int
	Status            string
	Instrumental      bool
	TagWritable       bool
	TagTitle          string
	TagArtist         string
	TagAlbum          string
	InlineKey         string
	LyricReview       string
	Manual            any
	Perfect           bool
	Verify            VerifyView
	Compare           CompareView
	Issues            []IssueView
	Extra             map[string]any
	raw               map[string]any
}

func (v TrackView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

// VerifyView 是核对结论的展示字段。
type VerifyView struct {
	Status string
	Sim    float64
	Source string
	At     int64
}

// CompareView 是三方比对结论的展示字段。
type CompareView struct {
	Verdict string
	Cov     float64
	Detail  string
	At      int64
}

// IssueView 是一条 issues 展示行；detail/extra 在访客投影里已递归脱敏。
type IssueView struct {
	Code   string
	Label  string
	Level  string
	Fix    string
	Detail string
	Extra  map[string]any
	raw    map[string]any
}

func (v IssueView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

// OrphanView 是孤儿歌词展示行。访客投影会清空 Path。
type OrphanView struct {
	Path  string
	Name  string
	Extra map[string]any
	raw   map[string]any
}

func (v OrphanView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}

var (
	libraryKnown = makeSet("albums", "artists", "orphans", "orphan_count")
	albumKnown   = makeSet("id", "name", "artist", "artist_id", "artist_kind", "dir", "path",
		"dir_name", "suggest", "state", "name_source", "platform_id", "cover", "single",
		"manual", "tag_locked", "ambiguous", "year", "discs", "version_diff", "title_rate",
		"title_hits", "version_count", "tracks_total", "songs_total", "meta_score",
		"stats", "track_ids", "merged_ids", "tracks")
	albumStatsKnown = makeSet("tracks", "ok", "bad", "warn", "missing", "no_timeline",
		"encoding", "timeline", "filename", "tag", "issues", "instrumental", "verified",
		"verify_bad", "info")
	artistKnown      = makeSet("id", "name", "cover", "artist_kind", "album_count", "album_ids", "albums", "stats")
	artistStatsKnown = makeSet("albums", "tracks", "missing", "issues")
	trackKnown       = makeSet("id", "path", "rel", "name", "title", "artist", "artist_raw",
		"artist_feat", "artist_id", "album", "album_name", "album_artist", "album_artist_tag",
		"album_id", "album_dir", "cover_embedded_path", "track_no", "disc", "year", "duration",
		"lrc_path", "lrc_name", "lrc_encoding", "lrc_lines", "status", "instrumental",
		"tag_writable", "tag_title", "tag_artist", "tag_album", "inline_key", "lyric_review",
		"manual", "perfect", "verify", "compare", "issues")
	issueKnown  = makeSet("code", "label", "level", "fix", "detail")
	orphanKnown = makeSet("path", "name")
)

func makeSet(keys ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		out[k] = struct{}{}
	}
	return out
}

func extraFields(o map[string]any, known map[string]struct{}) map[string]any {
	var out map[string]any
	for k, v := range o {
		if _, ok := known[k]; ok {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[k] = v
	}
	return out
}

func objItems(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, it := range x {
			if o, ok := it.(map[string]any); ok {
				out = append(out, o)
			}
		}
		return out
	}
	return nil
}

func libraryViewFromObj(o map[string]any) *LibraryView {
	if o == nil {
		return nil
	}
	v := &LibraryView{
		OrphanCount: int(core.NumOr(o["orphan_count"], 0)),
		Extra:       extraFields(o, libraryKnown),
		raw:         o,
	}
	for _, it := range objItems(o["albums"]) {
		v.Albums = append(v.Albums, albumViewFromObj(it))
	}
	for _, it := range objItems(o["artists"]) {
		v.Artists = append(v.Artists, artistViewFromObj(it))
	}
	for _, it := range objItems(o["orphans"]) {
		v.Orphans = append(v.Orphans, orphanViewFromObj(it))
	}
	return v
}

func albumViewFromObj(o map[string]any) AlbumView {
	v := AlbumView{
		ID: core.Str(o["id"]), Name: core.Str(o["name"]), Artist: core.Str(o["artist"]),
		ArtistID: core.Str(o["artist_id"]), ArtistKind: core.Str(o["artist_kind"]),
		Dir: core.Str(o["dir"]), Path: core.Str(o["path"]), DirName: core.Str(o["dir_name"]),
		Suggest: core.Str(o["suggest"]), State: core.Str(o["state"]),
		NameSource: core.Str(o["name_source"]), PlatformID: core.Str(o["platform_id"]),
		Cover: core.Str(o["cover"]), Single: core.Truthy(o["single"]),
		Manual: core.Truthy(o["manual"]), TagLocked: core.Truthy(o["tag_locked"]),
		Ambiguous: core.Truthy(o["ambiguous"]), Year: int(core.NumOr(o["year"], 0)),
		Discs: int(core.NumOr(o["discs"], 0)), VersionDiff: core.NumOr(o["version_diff"], 0),
		TitleRate: core.NumOr(o["title_rate"], 0), TitleHits: core.NumOr(o["title_hits"], 0),
		VersionCount: int(core.NumOr(o["version_count"], 0)),
		TracksTotal:  int(core.NumOr(o["tracks_total"], 0)),
		SongsTotal:   int(core.NumOr(o["songs_total"], 0)), MetaScore: core.NumOr(o["meta_score"], 0),
		TrackIDs:  core.ParseStringList(o["track_ids"]),
		MergedIDs: core.ParseStringList(o["merged_ids"]),
		Extra:     extraFields(o, albumKnown),
		raw:       o,
	}
	if st, ok := o["stats"].(map[string]any); ok {
		v.Stats = albumStatsViewFromObj(st)
	}
	for _, it := range objItems(o["tracks"]) {
		v.Tracks = append(v.Tracks, trackViewFromObj(it))
	}
	return v
}

func albumStatsViewFromObj(o map[string]any) AlbumStatsView {
	return AlbumStatsView{
		Tracks: int(core.NumOr(o["tracks"], 0)), OK: int(core.NumOr(o["ok"], 0)),
		Bad: int(core.NumOr(o["bad"], 0)), Warn: int(core.NumOr(o["warn"], 0)),
		Missing:    int(core.NumOr(o["missing"], 0)),
		NoTimeline: int(core.NumOr(o["no_timeline"], 0)),
		Encoding:   int(core.NumOr(o["encoding"], 0)), Timeline: int(core.NumOr(o["timeline"], 0)),
		Filename: int(core.NumOr(o["filename"], 0)), Tag: int(core.NumOr(o["tag"], 0)),
		Issues:       int(core.NumOr(o["issues"], 0)),
		Instrumental: int(core.NumOr(o["instrumental"], 0)),
		Verified:     int(core.NumOr(o["verified"], 0)),
		VerifyBad:    int(core.NumOr(o["verify_bad"], 0)), Info: int(core.NumOr(o["info"], 0)),
		Extra: extraFields(o, albumStatsKnown),
	}
}

func artistViewFromObj(o map[string]any) ArtistView {
	v := ArtistView{
		ID: core.Str(o["id"]), Name: core.Str(o["name"]), Cover: core.Str(o["cover"]),
		ArtistKind: core.Str(o["artist_kind"]), AlbumCount: int(core.NumOr(o["album_count"], 0)),
		AlbumIDs: core.ParseStringList(o["album_ids"]),
		Extra:    extraFields(o, artistKnown), raw: o,
	}
	if st, ok := o["stats"].(map[string]any); ok {
		v.Stats = ArtistStatsView{
			Albums: int(core.NumOr(st["albums"], 0)), Tracks: int(core.NumOr(st["tracks"], 0)),
			Missing: int(core.NumOr(st["missing"], 0)), Issues: int(core.NumOr(st["issues"], 0)),
			Extra: extraFields(st, artistStatsKnown),
		}
	}
	for _, it := range objItems(o["albums"]) {
		v.Albums = append(v.Albums, albumViewFromObj(it))
	}
	return v
}

func trackViewFromObj(o map[string]any) TrackView {
	v := TrackView{
		ID: core.Str(o["id"]), Path: core.Str(o["path"]), Rel: core.Str(o["rel"]),
		Name: core.Str(o["name"]), Title: core.Str(o["title"]), Artist: core.Str(o["artist"]),
		ArtistRaw: core.Str(o["artist_raw"]), ArtistFeat: core.Str(o["artist_feat"]),
		ArtistID: core.Str(o["artist_id"]), Album: core.Str(o["album"]),
		AlbumName: core.Str(o["album_name"]), AlbumArtist: core.Str(o["album_artist"]),
		AlbumArtistTag: core.Str(o["album_artist_tag"]), AlbumID: core.Str(o["album_id"]),
		AlbumDir: core.Str(o["album_dir"]), CoverEmbeddedPath: core.Str(o["cover_embedded_path"]),
		TrackNo: core.Str(o["track_no"]), Disc: core.Str(o["disc"]), Year: o["year"],
		Duration: core.NumOr(o["duration"], 0), LrcPath: core.Str(o["lrc_path"]),
		LrcName: core.Str(o["lrc_name"]), LrcEncoding: core.Str(o["lrc_encoding"]),
		LrcLines: int(core.NumOr(o["lrc_lines"], 0)), Status: core.Str(o["status"]),
		Instrumental: core.Truthy(o["instrumental"]), TagWritable: core.Truthy(o["tag_writable"]),
		TagTitle: core.Str(o["tag_title"]), TagArtist: core.Str(o["tag_artist"]),
		TagAlbum: core.Str(o["tag_album"]), InlineKey: core.Str(o["inline_key"]),
		LyricReview: core.Str(o["lyric_review"]), Manual: o["manual"],
		Perfect: core.Truthy(o["perfect"]),
		Verify:  verifyViewFromAny(o["verify"]),
		Compare: compareViewFromAny(o["compare"]),
		Issues:  issueViewsFromAny(o["issues"]),
		Extra:   extraFields(o, trackKnown),
		raw:     o,
	}
	return v
}

func verifyViewFromAny(v any) VerifyView {
	o, ok := v.(map[string]any)
	if !ok {
		return VerifyView{}
	}
	return VerifyView{
		Status: core.Str(o["status"]), Sim: core.NumOr(o["sim"], 0),
		Source: core.Str(o["source"]), At: int64(core.NumOr(o["at"], 0)),
	}
}

func compareViewFromAny(v any) CompareView {
	o, ok := v.(map[string]any)
	if !ok {
		return CompareView{}
	}
	return CompareView{
		Verdict: core.Str(o["verdict"]), Cov: core.NumOr(o["cov"], 0),
		Detail: core.Str(o["detail"]), At: int64(core.NumOr(o["at"], 0)),
	}
}

func issueViewsFromAny(v any) []IssueView {
	items := objItems(v)
	if len(items) == 0 {
		return nil
	}
	out := make([]IssueView, 0, len(items))
	for _, it := range items {
		out = append(out, IssueView{
			Code: core.Str(it["code"]), Label: core.Str(it["label"]),
			Level: core.Str(it["level"]), Fix: core.Str(it["fix"]),
			Detail: core.Str(it["detail"]), Extra: extraFields(it, issueKnown),
			raw: it,
		})
	}
	return out
}

func orphanViewFromObj(o map[string]any) OrphanView {
	return OrphanView{
		Path: core.Str(o["path"]), Name: core.Str(o["name"]),
		Extra: extraFields(o, orphanKnown), raw: o,
	}
}

// LibraryViewFromObj 把曲库原始快照转成只读类型化视图。
func LibraryViewFromObj(o map[string]any) *LibraryView { return libraryViewFromObj(o) }

// AlbumViewFromObj 把单张专辑原始对象转成只读类型化视图。
func AlbumViewFromObj(o map[string]any) AlbumView { return albumViewFromObj(o) }

// TrackViewFromObj 把单曲原始对象转成只读类型化视图。
func TrackViewFromObj(o map[string]any) TrackView { return trackViewFromObj(o) }
