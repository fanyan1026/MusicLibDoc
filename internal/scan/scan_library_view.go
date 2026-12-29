package scan

// 曲目列表行的展示字段：标题纠正、艺人兜底纠正与核对结论收窄。
import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// trackView 生成单首曲目的列表行。
func (lb *libraryBuild) trackView(a map[string]any, x map[string]any) map[string]any {
	instrumental, _ := x["instrumental"].(bool)
	var feat interface{} = x["artist_feat"]
	if feat == nil {
		feat = ""
	}
	issues := visibleIssues(x)
	issList := make([]interface{}, 0, len(issues))
	for _, i := range issues {
		issList = append(issList, i)
	}
	return map[string]any{
		"id":               core.Str(x["id"]),
		"name":             core.Str(x["name"]),
		"title":            viewTitle(x),
		"artist":           viewTrackArtist(x, a),
		"artist_raw":       viewArtistRaw(x, a),
		"artist_feat":      feat,
		"album":            core.Str(x["album"]),
		"album_name":       core.Str(x["album_name"]),
		"album_artist_tag": core.Str(x["album_artist_tag"]),
		"tag_writable":     x["tag_writable"] == true,
		"instrumental":     instrumental,
		"verify":           viewVerify(x),
		"compare":          viewCompare(x),
		"duration":         core.NumOr(x["duration"], 0),
		"status":           core.Str(x["status"]),
		"disc":             core.Str(x["disc"]),
		"track_no":         core.Str(x["track_no"]),
		"lrc_name":         core.OrDefault(core.Str(x["lrc_name"]), core.LrcNameOf(core.Str(x["lrc_path"]))),
		"lrc_lines":        core.NumOr(x["lrc_lines"], 0),
		"inline_key":       core.Str(x["inline_key"]),
		"lyric_review":     core.Str(x["lyric_review"]),
		"issues":           issList,
	}
}

// viewTitle 取展示标题。老库 title 可能是旧版本写坏的（空、或误写成歌手名），
// 以音频文件的真实 TITLE 标签为准纠正，不依赖文件名格式；只在疑似出错时才读
// 文件，避免整库几千首都做磁盘 IO。读不到标签才退回库值/文件名。
func viewTitle(x map[string]any) string {
	title := core.Str(x["title"])
	if title == "" || SameAudioName(title, core.Str(x["artist"])) ||
		SameAudioName(title, core.Str(x["tag_artist"])) {
		if real := readAudioTitleForView(core.Str(x["path"])); real != "" {
			title = real
		}
	}
	if title == "" {
		title = core.Str(x["name"])
	}
	return title
}

// viewArtistRaw 取艺人原值。若它也是被目录名兜底写坏的旧值（如
// 「2006 - Forever 新歌+精选 2CD」），用这张专辑已纠正的真实歌手替换；
// 正常标签（含客串艺人）一律不动。
func viewArtistRaw(x, a map[string]any) string {
	artistRaw := core.Str(x["artist_raw"])
	if artistRaw == "" {
		artistRaw = core.Str(x["artist"])
	}
	realArtist := core.Str(a["artist"])
	if artistRaw != "" && looksLikeAlbumAsArtist(artistRaw, core.Str(x["album_dir"])) && realArtist != "" {
		return realArtist
	}
	return artistRaw
}

// viewTrackArtist 同上，但作用于列表行的「艺人」显示值。
func viewTrackArtist(x, a map[string]any) string {
	trackArtist := core.Str(x["artist"])
	realArtist := core.Str(a["artist"])
	if trackArtist != "" && looksLikeAlbumAsArtist(trackArtist, core.Str(x["album_dir"])) && realArtist != "" {
		return realArtist
	}
	return trackArtist
}

// viewVerify 把核对结论收窄成前端需要的四个字段。
func viewVerify(x map[string]any) map[string]any {
	if v, ok := x["verify"].(map[string]any); ok {
		return map[string]any{"status": core.Str(v["status"]), "sim": core.NumOr(v["sim"], 0),
			"source": core.Str(v["source"]), "at": core.NumOr(v["at"], 0)}
	}
	return map[string]any{"status": "", "sim": 0, "source": "", "at": 0}
}

// viewCompare 把三方比对结论收窄成前端需要的四个字段。
func viewCompare(x map[string]any) map[string]any {
	if v, ok := x["compare"].(map[string]any); ok {
		return map[string]any{"verdict": core.Str(v["verdict"]), "cov": core.NumOr(v["cov"], 0),
			"detail": core.Str(v["detail"]), "at": core.NumOr(v["at"], 0)}
	}
	return map[string]any{"verdict": "", "cov": 0, "detail": "", "at": 0}
}
