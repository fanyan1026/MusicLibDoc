package codec

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// trackJSON 是 JSON 字段顺序快路径的显式序列化形状。字段顺序、类型和
// omitempty 语义与历史 model.Track 的导出字段逐一对应；model.Track 现在按
// 所有权嵌入状态分组，不能继续依赖 encoding/json 自动遍历结构体字段。
type trackJSON struct {
	ID          string  `json:"id"`
	Path        string  `json:"path,omitempty"`
	Rel         string  `json:"rel,omitempty"`
	Name        string  `json:"name,omitempty"`
	Title       string  `json:"title,omitempty"`
	Artist      string  `json:"artist,omitempty"`
	Album       string  `json:"album,omitempty"`
	AlbumArtist string  `json:"album_artist,omitempty"`
	AlbumID     string  `json:"album_id,omitempty"`
	ArtistID    string  `json:"artist_id,omitempty"`
	AlbumDir    string  `json:"album_dir,omitempty"`
	TrackNo     string  `json:"track_no,omitempty"`
	Disc        string  `json:"disc,omitempty"`
	Year        any     `json:"year,omitempty"`
	Duration    float64 `json:"duration,omitempty"`

	LrcPath     string `json:"lrc_path,omitempty"`
	LrcName     string `json:"lrc_name,omitempty"`
	LrcEncoding string `json:"lrc_encoding,omitempty"`
	LrcLines    int    `json:"lrc_lines,omitempty"`

	Status       string             `json:"status,omitempty"`
	Instrumental bool               `json:"instrumental,omitempty"`
	Manual       bool               `json:"manual,omitempty"`
	Perfect      bool               `json:"perfect,omitempty"`
	Verify       *model.TrackVerify `json:"verify,omitempty"`
	Issues       []model.Issue      `json:"issues,omitempty"`

	AlbumName        string  `json:"album_name,omitempty"`
	AlbumDisplay     string  `json:"album_display,omitempty"`
	AlbumArtistTag   string  `json:"album_artist_tag,omitempty"`
	AlbumArtistKind  string  `json:"album_artist_kind,omitempty"`
	AlbumArtistShare float64 `json:"album_artist_share,omitempty"`
	IsSingle         bool    `json:"is_single,omitempty"`

	ArtistMain  string   `json:"artist_main,omitempty"`
	ArtistRaw   string   `json:"artist_raw,omitempty"`
	ArtistFeat  []string `json:"artist_feat,omitempty"`
	ArtistKind  string   `json:"artist_kind,omitempty"`
	DirArtist   string   `json:"dir_artist,omitempty"`
	DirAlbum    string   `json:"dir_album,omitempty"`
	DirAlbumRaw string   `json:"dir_album_raw,omitempty"`
	DiscDir     string   `json:"disc_dir,omitempty"`

	TagTitle          string `json:"tag_title,omitempty"`
	TagArtist         string `json:"tag_artist,omitempty"`
	TagAlbum          string `json:"tag_album,omitempty"`
	TagTrack          string `json:"tag_track,omitempty"`
	TagSource         string `json:"tag_source,omitempty"`
	TagWritable       bool   `json:"tag_writable,omitempty"`
	CoverEmbeddedPath string `json:"cover_embedded_path,omitempty"`
	CoverHash         string `json:"cover_hash,omitempty"`
	CoverEmbedded     any    `json:"cover_embedded,omitempty"`
	InlineKey         string `json:"inline_key,omitempty"`
	Mtime             int64  `json:"mtime,omitempty"`
	Size              int64  `json:"size,omitempty"`

	Sig               any                      `json:"sig,omitempty"`
	Rules             string                   `json:"rules,omitempty"`
	Reused            bool                     `json:"reused,omitempty"`
	LrcTrans          bool                     `json:"lrc_trans,omitempty"`
	LrcFP             string                   `json:"lrc_fp,omitempty"`
	EditedAt          int64                    `json:"edited_at,omitempty"`
	FlagsAt           int64                    `json:"flags_at,omitempty"`
	FixedActions      []any                    `json:"fixed_actions,omitempty"`
	AutoSig           string                   `json:"auto_sig,omitempty"`
	AutoAt            int64                    `json:"auto_at,omitempty"`
	AutoTry           int                      `json:"auto_try,omitempty"`
	AutoTrySig        string                   `json:"auto_try_sig,omitempty"`
	NotBilingual      bool                     `json:"notbilingual,omitempty"`
	NotBilingualNote  string                   `json:"notbilingual_note,omitempty"`
	PerfectNote       string                   `json:"perfect_note,omitempty"`
	InstrumentalBy    string                   `json:"instrumental_by,omitempty"`
	LyricReview       string                   `json:"lyric_review,omitempty"`
	LyricReviewCode   string                   `json:"lyric_review_code,omitempty"`
	LyricReviewParams *model.LyricReviewParams `json:"lyric_review_params,omitempty"`
	Compare           *model.TrackCompare      `json:"compare,omitempty"`
	Lossless          *model.TrackLossless     `json:"lossless,omitempty"`
	LrcWriteError     string                   `json:"lrc_write_error,omitempty"`
	IssueCount        int                      `json:"issue_count,omitempty"`
	PrevID            string                   `json:"prev_id,omitempty"`
}

func trackJSONOf(t model.Track) trackJSON {
	return trackJSON{
		ID: t.ID, Path: t.Path, Rel: t.Rel, Name: t.Name, Title: t.Title,
		Artist: t.Artist, Album: t.Album, AlbumArtist: t.AlbumArtist,
		AlbumID: t.AlbumID, ArtistID: t.ArtistID, AlbumDir: t.AlbumDir,
		TrackNo: t.TrackNo, Disc: t.Disc, Year: t.Year, Duration: t.Duration,
		LrcPath: t.LrcPath, LrcName: t.LrcName, LrcEncoding: t.LrcEncoding, LrcLines: t.LrcLines,
		Status: t.Status, Instrumental: t.Instrumental, Manual: t.Manual, Perfect: t.Perfect,
		Verify: t.Verify, Issues: t.Issues,
		AlbumName: t.AlbumName, AlbumDisplay: t.AlbumDisplay,
		AlbumArtistTag: t.AlbumArtistTag, AlbumArtistKind: t.AlbumArtistKind,
		AlbumArtistShare: t.AlbumArtistShare, IsSingle: t.IsSingle,
		ArtistMain: t.ArtistMain, ArtistRaw: t.ArtistRaw, ArtistFeat: t.ArtistFeat,
		ArtistKind: t.ArtistKind, DirArtist: t.DirArtist, DirAlbum: t.DirAlbum,
		DirAlbumRaw: t.DirAlbumRaw, DiscDir: t.DiscDir,
		TagTitle: t.TagTitle, TagArtist: t.TagArtist, TagAlbum: t.TagAlbum,
		TagTrack: t.TagTrack, TagSource: t.TagSource, TagWritable: t.TagWritable,
		CoverEmbeddedPath: t.CoverEmbeddedPath, CoverHash: t.CoverHash,
		CoverEmbedded: t.CoverEmbedded, InlineKey: t.InlineKey, Mtime: t.Mtime, Size: t.Size,
		Sig: t.Sig, Rules: t.Rules, Reused: t.Reused, LrcTrans: t.LrcTrans, LrcFP: t.LrcFP,
		EditedAt: t.EditedAt, FlagsAt: t.FlagsAt, FixedActions: t.FixedActions,
		AutoSig: t.AutoSig, AutoAt: t.AutoAt, AutoTry: t.AutoTry, AutoTrySig: t.AutoTrySig,
		NotBilingual: t.NotBilingual, NotBilingualNote: t.NotBilingualNote,
		PerfectNote: t.PerfectNote, InstrumentalBy: t.InstrumentalBy,
		LyricReview: t.LyricReview, LyricReviewCode: t.LyricReviewCode,
		LyricReviewParams: t.LyricReviewParams, Compare: t.Compare, Lossless: t.Lossless,
		LrcWriteError: t.LrcWriteError, IssueCount: t.IssueCount, PrevID: t.PrevID,
	}
}
