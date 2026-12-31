package readmodel

// 视图投影：把曲库对象裁剪成前端可见字段（脱敏 + 骨架）。
// 对外只暴露类型化视图（LibraryView / AlbumView / TrackView），map[string]any 只在本文件
// 内部和扫描层缓存之间流转；JSON 写出仍以 raw 快照为准，保持前端协议不变。

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// TrackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func TrackForViewer(t model.Track) TrackView {
	return trackViewFromObj(trackForViewerObj(codec.Obj(t)))
}

// trackForViewerObj 复制曲目并脱敏。所有 *_path / *_dir 都是部署路径字段，
// 直接移除；issues/verify/compare 这类自由结构以及保存底层错误文案的
// lrc_write_error 也可能带绝对路径，全部递归走 maskIssueValue。
func trackForViewerObj(t map[string]any) map[string]any {
	cp := core.CopyObj(t)
	for k := range cp {
		if k == "path" || k == "album_dir" || strings.HasSuffix(k, "_path") || strings.HasSuffix(k, "_dir") {
			delete(cp, k)
		}
	}
	for _, k := range []string{"issues", "verify", "compare", "lrc_write_error"} {
		if v, ok := cp[k]; ok {
			cp[k] = maskIssueValue(v)
		}
	}
	// 未知/插件/旧库扩展字段（如 fixed_actions、plugin_info）可能是自由结构，
	// 不能指望字段名都带 *_path；除明确的展示/元数据键外，其余值递归脱敏。
	for k, v := range cp {
		if viewerTrackTextKey[k] || k == "issues" || k == "verify" || k == "compare" || k == "lrc_write_error" {
			continue
		}
		cp[k] = maskIssueValue(v)
	}
	return cp
}

// viewerTrackTextKey 是允许按原样展示的曲目元数据键（标题/歌手/专辑等可能
// 正常包含 "/"）；其余字段（含全部 Extra）统一走路径脱敏。
var viewerTrackTextKey = map[string]bool{
	"id": true, "rel": true, "name": true, "title": true, "artist": true,
	"album": true, "album_artist": true, "album_id": true, "artist_id": true,
	"track_no": true, "disc": true, "genre": true, "date": true,
	"lrc_name": true, "lrc_encoding": true, "lrc_lines": true,
	"status": true, "instrumental": true, "manual": true, "perfect": true,
	"notbilingual": true, "duration": true, "year": true, "format": true,
	"codec": true, "mime": true, "source": true, "lyric_review": true,
	"lyric_review_code": true, "lyric_review_params": true,
}

// 访客脱敏的路径边界：
//   - 目录段允许内部空格（/vol1/1000/My Music/Album/01.flac），否则只遮到 My 会把
//     目录后半段和文件名一起留给访客；
//   - 最后一段只有带扩展名时才允许内部空格，避免把「01.flac 读取失败」里的说明吞进文件名；
//   - URL 先替换成占位符摘掉，防止 https://host/a/b 被当成绝对路径破坏原文。
const (
	viewerPathSeg    = `[^\s\\/"',;:<>|]+`
	viewerPathDirSeg = viewerPathSeg + `(?:[ \t]+` + viewerPathSeg + `)*`
	viewerPathFinal  = viewerPathSeg + `(?:[ \t]+` + viewerPathSeg + `)*\.[A-Za-z0-9]{1,8}|` + viewerPathSeg
	viewerPathCore   = `(?:[A-Za-z]:[\\/]|\\\\[^\s\\/]+[\\/][^\s\\/]+[\\/]|//[^\s\\/]+/[^\s\\/]+/|/)(?:` + viewerPathDirSeg + `[\\/])*(?:` + viewerPathFinal + `)`
	// 路径开头必须位于文本起点或非 ASCII 字母数字之后：避免把 Pop/Rock、7/12、
	// 1/2 拍这类含斜杠的普通文本误判成绝对路径；中文里「见/vol1/...」仍会脱敏。
	viewerPathPattern = `(?i)(^|[^A-Za-z0-9])(` + viewerPathCore + `)`
)

var (
	viewerURLRe  = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s]+`)
	viewerPathRe = regexp.MustCompile(viewerPathPattern)
)

// maskPathTokens 把文本里的绝对路径换成「…/文件名」：访客看得到「哪首歌有问题」，
// 看不到服务器的目录结构。URL 保持原文。
func maskPathTokens(s string) string {
	if s == "" || !strings.ContainsAny(s, "/\\") {
		return s
	}
	var urls []string
	s = viewerURLRe.ReplaceAllStringFunc(s, func(u string) string {
		urls = append(urls, u)
		return "\x00u" + strconv.Itoa(len(urls)-1) + "\x00"
	})
	matches := viewerPathRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) > 0 {
		var b strings.Builder
		last := 0
		for _, m := range matches {
			start, end := m[4], m[5]
			b.WriteString(s[last:start])
			base := path.Base(strings.ReplaceAll(s[start:end], "\\", "/"))
			b.WriteString("…/" + base)
			last = end
		}
		b.WriteString(s[last:])
		s = b.String()
	}
	for i, u := range urls {
		s = strings.ReplaceAll(s, "\x00u"+strconv.Itoa(i)+"\x00", u)
	}
	return s
}

func maskIssue(it map[string]any) map[string]any {
	cp := core.CopyObj(it)
	for k, v := range cp {
		cp[k] = maskIssueValue(v)
	}
	return cp
}

// maskIssueValue 递归脱敏 issue 里所有字符串，包括 extra 这类自由结构，
// 确保 extra.target_lrc / extra.backup 等嵌套字段的绝对路径不会漏给访客。
func maskIssueValue(v interface{}) interface{} {
	switch x := v.(type) {
	case string:
		return maskPathTokens(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = maskIssueValue(e)
		}
		return out
	case model.NoteParams:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = maskIssueValue(e)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, e := range x {
			out[k] = maskPathTokens(e)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, e := range x {
			out[i] = maskIssue(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = maskIssueValue(e)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = maskPathTokens(e)
		}
		return out
	default:
		return v
	}
}

// viewerAlbumObj 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func viewerAlbumObj(a map[string]any) map[string]any {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	// 专辑视图里嵌着整份曲目列表时同样要脱敏，否则 /api/library 换个字段
	// 就能拿到路径。
	if v, ok := cp["tracks"]; ok {
		cp["tracks"] = tracksForViewer(v)
	}
	return cp
}

// tracksForViewer 把专辑内嵌的曲目逐条走访客脱敏；未知结构与非法元素一律丢弃，
// 宁可返回空列表也不能把原始对象（可能带 path/dir）透给访客。
func tracksForViewer(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, t := range list {
			out = append(out, trackForViewerObj(t))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if t, ok := it.(map[string]any); ok {
				out = append(out, trackForViewerObj(t))
			}
		}
		return out
	}
	return []map[string]any{}
}

// viewerAlbums 按列表的类型（[]map[string]any / []interface{}）逐个脱敏；
// 未知结构与非法元素 fail-closed，避免原样带出 dir/path/tracks。
func viewerAlbums(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, a := range list {
			out = append(out, viewerAlbumObj(a))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(map[string]any); ok {
				out = append(out, viewerAlbumObj(a))
			}
		}
		return out
	}
	return []map[string]any{}
}

func viewerOrphans(v interface{}) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(list))
		for _, o := range list {
			cp := core.CopyObj(o)
			delete(cp, "path")
			out = append(out, cp)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(map[string]any); ok {
				cp := core.CopyObj(o)
				delete(cp, "path")
				out = append(out, cp)
			}
		}
		return out
	}
	return []map[string]any{}
}

// libraryForViewerObj 去掉只读访客不应看到的绝对路径。专辑在 /api/library
// 的 albums 和 artists[].albums 各有一份，两处都要脱敏，否则换条路径就能拿到目录。
func libraryForViewerObj(lib map[string]any) map[string]any {
	cp := core.CopyObj(lib)
	if cp == nil {
		return nil
	}
	if v, ok := cp["albums"]; ok {
		cp["albums"] = viewerAlbums(v)
	}
	if v, ok := cp["orphans"]; ok {
		cp["orphans"] = viewerOrphans(v)
	}
	if artists, ok := cp["artists"]; ok {
		switch list := artists.(type) {
		case []map[string]any:
			out := make([]map[string]any, 0, len(list))
			for _, a := range list {
				ac := core.CopyObj(a)
				if v, ok := ac["albums"]; ok {
					ac["albums"] = viewerAlbums(v)
				}
				out = append(out, ac)
			}
			cp["artists"] = out
		case []interface{}:
			out := make([]interface{}, 0, len(list))
			for _, it := range list {
				if a, ok := it.(map[string]any); ok {
					ac := core.CopyObj(a)
					if v, ok := ac["albums"]; ok {
						ac["albums"] = viewerAlbums(v)
					}
					out = append(out, ac)
				}
			}
			cp["artists"] = out
		default:
			// 非预期类型 fail-closed：直接移除，别把原始对象透给访客。
			delete(cp, "artists")
		}
	}
	return cp
}

// shallowCopyObj 只复制顶层 map。骨架投影只会 delete/替换本层键，嵌套 stats 等
// 字段按只读约定共享，避免大库列表投影对每张专辑/歌手再做一轮深拷贝。
func shallowCopyObj(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// viewerSkeletonObj 同时做「只读访客脱敏」和「骨架剥离曲目」，一次复制完成。
// 以前先 libraryForViewer 复制整份曲库（每张专辑都复制一遍），再 Skeleton
// 又逐张专辑复制一遍，大库首屏要多付一整轮对象分配。
func viewerSkeletonObj(lib map[string]any, compact ...bool) map[string]any {
	if lib == nil {
		return nil
	}
	small := len(compact) > 0 && compact[0]
	out := shallowCopyObj(lib)
	// 专辑骨架按 id 也能被艺人名下的同一张专辑复用，所以索引要跨两段共享。
	byID := map[string]map[string]any{}
	if raw, exists := lib["albums"]; exists {
		if sk, ok := skeletonAlbums(raw, byID, small); ok {
			out["albums"] = sk
		} else {
			out["albums"] = []map[string]any{}
		}
	}
	if raw, exists := lib["artists"]; exists {
		if sk, ok := skeletonArtists(raw, byID, small); ok {
			out["artists"] = sk
		} else {
			out["artists"] = []map[string]any{}
		}
	}
	if v, ok := lib["orphans"]; ok {
		out["orphans"] = viewerOrphans(v)
	}
	return out
}

// skeletonAlbum 去掉本地路径与曲目，只留列表页需要的字段。
func skeletonAlbum(a map[string]any, compact bool) map[string]any {
	c := shallowCopyObj(a)
	delete(c, "dir")
	delete(c, "path")
	delete(c, "tracks")
	if compact {
		delete(c, "track_ids")
		delete(c, "merged_ids")
	}
	return c
}

// skeletonAlbums 复制专辑列表并回填 id → 骨架 的索引（供艺人段复用同一份副本）。
// 第二个返回值表示列表类型是已知的两种之一：都不是就原样保留，不动 out["albums"]。
func skeletonAlbums(v interface{}, byID map[string]map[string]any, compact bool) (interface{}, bool) {
	switch list := v.(type) {
	case []map[string]any:
		sk := make([]map[string]any, 0, len(list))
		for _, a := range list {
			c := skeletonAlbum(a, compact)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		return sk, true
	case []interface{}:
		sk := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(map[string]any); ok {
				c := skeletonAlbum(a, compact)
				sk = append(sk, c)
				byID[core.Str(a["id"])] = c
			}
		}
		return sk, true
	}
	return nil, false
}

// skeletonArtists 复制艺人列表，名下的专辑换成已算好的骨架。
// compact 时前端列表页只需要歌手 id/name/album_count，去掉整份 albums/album_ids 副本。
func skeletonArtists(v interface{}, byID map[string]map[string]any, compact bool) (interface{}, bool) {
	switch list := v.(type) {
	case []map[string]any:
		as := make([]map[string]any, 0, len(list))
		for _, ar := range list {
			c := shallowCopyObj(ar)
			if compact {
				delete(c, "albums")
				delete(c, "album_ids")
			} else {
				c["albums"] = skeletonArtistAlbums(ar["albums"], byID)
			}
			as = append(as, c)
		}
		return as, true
	case []interface{}:
		as := make([]interface{}, 0, len(list))
		for _, it := range list {
			if ar, ok := it.(map[string]any); ok {
				c := shallowCopyObj(ar)
				if compact {
					delete(c, "albums")
					delete(c, "album_ids")
				} else {
					c["albums"] = skeletonArtistAlbums(ar["albums"], byID)
				}
				as = append(as, c)
			}
		}
		return as, true
	}
	return nil, false
}

// skeletonArtistAlbums 把艺人名下的专辑换成骨架：索引里已有就直接复用，
// 索引里没有（例如只出现在艺人子树里的专辑）就地剥一份。
func skeletonArtistAlbums(v interface{}, byID map[string]map[string]any) interface{} {
	switch list := v.(type) {
	case []map[string]any:
		res := make([]map[string]any, 0, len(list))
		for _, al := range list {
			if c, ok := byID[core.Str(al["id"])]; ok {
				res = append(res, c)
				continue
			}
			res = append(res, skeletonAlbum(al, false))
		}
		return res
	case []interface{}:
		res := make([]interface{}, 0, len(list))
		for _, it := range list {
			if al, ok := it.(map[string]any); ok {
				if c, hit := byID[core.Str(al["id"])]; hit {
					res = append(res, c)
					continue
				}
				res = append(res, skeletonAlbum(al, false))
			}
		}
		return res
	}
	return []map[string]any{}
}

// skeletonStrippedAlbum 复制管理员骨架里的单张专辑并剥掉曲目明细。
func skeletonStrippedAlbum(a map[string]any, compact bool) map[string]any {
	c := shallowCopyObj(a)
	delete(c, "tracks")
	if compact {
		delete(c, "track_ids")
		delete(c, "merged_ids")
	}
	return c
}

// skeletonObjAlbums 处理 []map[string]any 与 JSON 反序列化得到的 []any 两种列表，
// 并回填 id → 骨架 的索引供艺人子树复用。
func skeletonObjAlbums(v any, byID map[string]map[string]any, compact bool) any {
	switch list := v.(type) {
	case []map[string]any:
		sk := make([]map[string]any, 0, len(list))
		for _, a := range list {
			c := skeletonStrippedAlbum(a, compact)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		return sk
	case []any:
		sk := make([]any, 0, len(list))
		for _, it := range list {
			a, ok := it.(map[string]any)
			if !ok {
				continue
			}
			c := skeletonStrippedAlbum(a, compact)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		return sk
	}
	return []map[string]any{}
}

// skeletonObjArtistAlbums 剥掉艺人名下专辑的曲目，优先复用 albums 段已生成的骨架。
func skeletonObjArtistAlbums(v any, byID map[string]map[string]any) any {
	if v == nil {
		return nil
	}
	switch list := v.(type) {
	case []map[string]any:
		res := make([]map[string]any, 0, len(list))
		for _, al := range list {
			if c, ok := byID[core.Str(al["id"])]; ok {
				res = append(res, c)
				continue
			}
			res = append(res, skeletonStrippedAlbum(al, false))
		}
		return res
	case []any:
		res := make([]any, 0, len(list))
		for _, it := range list {
			al, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if c, ok := byID[core.Str(al["id"])]; ok {
				res = append(res, c)
				continue
			}
			res = append(res, skeletonStrippedAlbum(al, false))
		}
		return res
	}
	return []map[string]any{}
}

// skeletonObjArtist 复制单个艺人并按 compact 规则处理名下专辑。
func skeletonObjArtist(ar map[string]any, byID map[string]map[string]any, compact bool) map[string]any {
	c := shallowCopyObj(ar)
	if compact {
		delete(c, "albums")
		delete(c, "album_ids")
	} else if raw, ok := ar["albums"]; ok {
		c["albums"] = skeletonObjArtistAlbums(raw, byID)
	}
	return c
}

// skeletonObjArtists 处理 []map[string]any 与 []any 两种艺人列表。
func skeletonObjArtists(v any, byID map[string]map[string]any, compact bool) any {
	switch list := v.(type) {
	case []map[string]any:
		as := make([]map[string]any, 0, len(list))
		for _, ar := range list {
			as = append(as, skeletonObjArtist(ar, byID, compact))
		}
		return as
	case []any:
		as := make([]any, 0, len(list))
		for _, it := range list {
			ar, ok := it.(map[string]any)
			if !ok {
				continue
			}
			as = append(as, skeletonObjArtist(ar, byID, compact))
		}
		return as
	}
	return []map[string]any{}
}

// skeletonObj 返回曲库视图的「专辑骨架」：结构完全一致，只把每张专辑的
// tracks（曲目明细视图）剥掉。albums 和 artists[].albums 引用的是同一批
// map，不能原地删键，必须逐层复制，避免破坏缓存里的完整视图。
func skeletonObj(lib map[string]any, compact ...bool) map[string]any {
	if lib == nil {
		return nil
	}
	small := len(compact) > 0 && compact[0]
	byID := map[string]map[string]any{}
	out := shallowCopyObj(lib)
	if raw, ok := lib["albums"]; ok {
		out["albums"] = skeletonObjAlbums(raw, byID, small)
	}
	if raw, ok := lib["artists"]; ok {
		out["artists"] = skeletonObjArtists(raw, byID, small)
	}
	return out
}

// albumByIDObj 从完整曲库视图里取一张专辑（带 tracks）。骨架版没有曲目，
// 所以按 id 补齐时直接读完整视图，不重新计算。兼容生产原始投影的
// []map[string]any 与 JSON 解码后的 []any。
func albumByIDObj(lib map[string]any, id string) map[string]any {
	for _, a := range objItems(lib["albums"]) {
		if core.Str(a["id"]) == id {
			return a
		}
	}
	return nil
}

// ViewerSkeletonObj 返回只读访客可见的骨架投影。
func ViewerSkeletonObj(lib map[string]any, compact ...bool) map[string]any {
	return viewerSkeletonObj(lib, compact...)
}

// SkeletonObj 返回管理员骨架投影（剥离曲目列表）。
func SkeletonObj(lib map[string]any, compact ...bool) map[string]any {
	return skeletonObj(lib, compact...)
}

// LibraryForViewerObj 返回只读访客可见的完整曲库投影。
func LibraryForViewerObj(lib map[string]any) map[string]any { return libraryForViewerObj(lib) }

// ViewerAlbumObj 返回只读访客可见的单张专辑投影。
func ViewerAlbumObj(a map[string]any) map[string]any { return viewerAlbumObj(a) }

// AlbumByIDObj 在曲库原始对象中按 id 查找专辑。
func AlbumByIDObj(lib map[string]any, id string) map[string]any { return albumByIDObj(lib, id) }
