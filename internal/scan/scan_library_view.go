package scan

// 曲目列表行的展示字段：标题纠正、艺人兜底纠正与核对结论收窄。
import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// trackView 生成单首曲目的列表行。
func (lb *libraryBuild) trackView(a map[string]any, x model.Track) map[string]any {
	var feat interface{} = x.Extra["artist_feat"]
	if feat == nil {
		feat = ""
	}
	issues := visibleIssues(x)
	issList := make([]interface{}, 0, len(issues))
	for _, i := range issues {
		issList = append(issList, i)
	}
	tagWritable, _ := x.Extra["tag_writable"].(bool)
	lrcName := x.LrcName
	if lrcName == "" {
		lrcName = core.LrcNameOf(x.LrcPath)
	}
	return map[string]any{
		"id":               x.ID,
		"name":             x.Name,
		"title":            viewTitle(x),
		"artist":           viewTrackArtist(x, a),
		"artist_raw":       viewArtistRaw(x, a),
		"artist_feat":      feat,
		"album":            x.Album,
		"album_name":       core.Str(x.Extra["album_name"]),
		"album_artist_tag": core.Str(x.Extra["album_artist_tag"]),
		"tag_writable":     tagWritable,
		"instrumental":     x.Instrumental,
		"verify":           viewVerify(x),
		"compare":          viewCompare(x),
		"duration":         x.Duration,
		"status":           x.Status,
		"disc":             x.Disc,
		"track_no":         x.TrackNo,
		"lrc_name":         lrcName,
		"lrc_lines":        x.LrcLines,
		"inline_key":       core.Str(x.Extra["inline_key"]),
		"lyric_review":     core.Str(x.Extra["lyric_review"]),
		"issues":           issList,
	}
}

// viewTitle 取展示标题。老库 title 可能是旧版本写坏的（空、或误写成歌手名），
// 以音频文件的真实 TITLE 标签为准纠正，不依赖文件名格式；只在疑似出错时才读
// 文件，避免整库几千首都做磁盘 IO。读不到标签才退回库值/文件名。
func viewTitle(x model.Track) string {
	title := x.Title
	if title == "" || SameAudioName(title, x.Artist) ||
		SameAudioName(title, core.Str(x.Extra["tag_artist"])) {
		if real := readAudioTitleForView(x.Path); real != "" {
			title = real
		}
	}
	if title == "" {
		title = x.Name
	}
	return title
}

// viewArtistRaw 取艺人原值。若它也是被目录名兜底写坏的旧值（如
// 「2006 - Forever 新歌+精选 2CD」），用这张专辑已纠正的真实歌手替换；
// 正常标签（含客串艺人）一律不动。
func viewArtistRaw(x model.Track, a map[string]any) string {
	artistRaw := core.Str(x.Extra["artist_raw"])
	if artistRaw == "" {
		artistRaw = x.Artist
	}
	realArtist := core.Str(a["artist"])
	if artistRaw != "" && looksLikeAlbumAsArtist(artistRaw, x.AlbumDir) && realArtist != "" {
		return realArtist
	}
	return artistRaw
}

// viewTrackArtist 同上，但作用于列表行的「艺人」显示值。
func viewTrackArtist(x model.Track, a map[string]any) string {
	trackArtist := x.Artist
	realArtist := core.Str(a["artist"])
	if trackArtist != "" && looksLikeAlbumAsArtist(trackArtist, x.AlbumDir) && realArtist != "" {
		return realArtist
	}
	return trackArtist
}

// viewVerify 把核对结论收窄成前端需要的四个字段。
func viewVerify(x model.Track) map[string]any {
	if x.Verify != nil {
		return map[string]any{"status": x.Verify.Status, "sim": x.Verify.Sim,
			"source": x.Verify.Source, "at": x.Verify.At}
	}
	return map[string]any{"status": "", "sim": 0, "source": "", "at": 0}
}

// viewCompare 把三方比对结论收窄成前端需要的四个字段。
func viewCompare(x model.Track) map[string]any {
	if v, ok := x.Extra["compare"].(map[string]any); ok {
		return map[string]any{"verdict": core.Str(v["verdict"]), "cov": core.NumOr(v["cov"], 0),
			"detail": core.Str(v["detail"]), "at": core.NumOr(v["at"], 0)}
	}
	return map[string]any{"verdict": "", "cov": 0, "detail": "", "at": 0}
}
