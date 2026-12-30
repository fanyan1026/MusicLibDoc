package model

// 本文件是 model 的旧记录/JSON 编解码边界：data/tracks.json、SQLite 行与旧 map
// 接口通过这里的 FromObj/Obj 与类型化实体互转。业务领域代码优先使用实体字段与
// Clone；内部转换 helper（issueFromObj、trackVerifyFromObj、Issue.obj、Verify.obj）
// 不对外导出，新增跨层参数不要直接暴露动态 map。

import (
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// TrackFromObj 把旧 map 记录转成 Track；未知字段进 Extra。
func TrackFromObj(o map[string]any) Track {
	return trackFromObj(o)
}

func trackFromObj(o map[string]any) Track {
	t := Track{Extra: map[string]any{}}
	// "disc" 是曲库规范字段；"disc_no" 是早期 typed 误写的别名。
	if v, ok := o["disc"]; ok {
		t.Disc = core.Str(v)
	} else if v, ok := o["disc_no"]; ok {
		t.Disc = core.Str(v)
	}
	for k, v := range o {
		if trackStringField(&t, k, v) {
			continue
		}
		switch k {
		case "duration":
			t.Duration = core.NumOr(v, 0)
		case "lrc_lines":
			t.LrcLines = int(core.NumOr(v, 0))
		case "instrumental":
			t.Instrumental = core.Truthy(v)
		case "manual":
			// 旧库 manual 是 {perfect, instrumental, notbilingual} 对象，不是 bool；
			// 对象解析进 ManualState 保留原始键，bool 形态继续由 Manual 兼容位表达。
			if m, ok := v.(map[string]any); ok {
				t.ManualState = manualFromMap(m)
				t.Manual = len(m) > 0
			} else {
				t.Manual = core.Truthy(v)
			}
		case "perfect":
			t.Perfect = core.Truthy(v)
		case "verify":
			if m, ok := v.(map[string]any); ok {
				t.Verify = trackVerifyFromObj(m)
			}
		case "issues":
			t.Issues = issuesFromAny(v)
		case "year":
			t.Year = v
		default:
			if !decodeTrackExtended(&t, k, v) {
				t.Extra[k] = v
			}
		}
	}
	return t
}

func issuesFromAny(v any) []Issue {
	var arr []map[string]any
	switch x := v.(type) {
	case []interface{}:
		arr = make([]map[string]any, 0, len(x))
		for _, iv := range x {
			if im, ok := iv.(map[string]any); ok {
				arr = append(arr, im)
			}
		}
	case []map[string]any:
		arr = x
	default:
		return nil
	}
	out := make([]Issue, 0, len(arr))
	for _, im := range arr {
		out = append(out, issueFromObj(im))
	}
	return out
}

func trackStringField(t *Track, k string, v any) bool {
	switch k {
	case "id":
		t.ID = core.Str(v)
	case "path":
		t.Path = core.Str(v)
	case "rel":
		t.Rel = core.Str(v)
	case "name":
		t.Name = core.Str(v)
	case "title":
		t.Title = core.Str(v)
	case "artist":
		t.Artist = core.Str(v)
	case "album":
		t.Album = core.Str(v)
	case "album_artist":
		t.AlbumArtist = core.Str(v)
	case "album_id":
		t.AlbumID = core.Str(v)
	case "artist_id":
		t.ArtistID = core.Str(v)
	case "album_dir":
		t.AlbumDir = core.Str(v)
	case "track_no":
		t.TrackNo = core.Str(v)
	case "disc", "disc_no":
		// 由 trackFromObj 预处理：优先 disc，兼容旧别名 disc_no。
	case "lrc_path":
		t.LrcPath = core.Str(v)
	case "lrc_name":
		t.LrcName = core.Str(v)
	case "lrc_encoding":
		t.LrcEncoding = core.Str(v)
	case "status":
		t.Status = core.Str(v)
	default:
		return false
	}
	return true
}

// Obj 转回 map[string]any；Extra 先铺底，已知字段覆盖。
// 默认深拷贝 raw；传 readOnly=true 时只浅层复制 raw，嵌套容器共享只读数据，
// 供十万级列表骨架构建/落库编码等确认不回写嵌套值的边界使用，调用方不得修改
// 返回值里的嵌套 map/slice。
func (t Track) Obj(readOnly ...bool) map[string]any {
	return t.obj(!(len(readOnly) > 0 && readOnly[0]))
}

func (t Track) objBase(deep bool) map[string]any {
	if len(t.Extra) == 0 {
		return map[string]any{}
	}
	if deep {
		return core.CopyObj(t.Extra)
	}
	o := make(map[string]any, len(t.Extra)+24)
	for k, v := range t.Extra {
		o[k] = v
	}
	return o
}

func (t Track) obj(deep bool) map[string]any {
	o := t.objBase(deep)
	writeTrackExtended(t, o, deep)
	put := func(k string, v any) {
		if v != nil && core.Str(v) != "" {
			o[k] = v
		}
	}
	put("id", t.ID)
	put("path", t.Path)
	put("rel", t.Rel)
	put("name", t.Name)
	put("title", t.Title)
	put("artist", t.Artist)
	put("album", t.Album)
	put("album_artist", t.AlbumArtist)
	put("album_id", t.AlbumID)
	put("artist_id", t.ArtistID)
	put("album_dir", t.AlbumDir)
	put("track_no", t.TrackNo)
	put("disc", t.Disc)
	put("year", t.Year)
	delete(o, "disc_no") // 旧 typed 别名统一写回规范字段 disc
	put("lrc_path", t.LrcPath)
	put("lrc_name", t.LrcName)
	put("lrc_encoding", t.LrcEncoding)
	put("status", t.Status)
	if t.Duration != 0 {
		o["duration"] = t.Duration
	}
	if t.LrcLines != 0 {
		o["lrc_lines"] = t.LrcLines
	}
	if t.Instrumental {
		o["instrumental"] = true
	}
	if t.ManualState != nil {
		o["manual"] = t.ManualState.toMap()
	} else if t.Manual {
		o["manual"] = true
	}
	if t.Perfect {
		o["perfect"] = true
	}
	putTrackVerifyObj(o, t.Verify)
	if t.Issues != nil {
		// 非 nil 空切片必须输出 []：清空问题后前端会按数组读取，不能留 null 或丢字段。
		o["issues"] = trackIssuesToAny(t.Issues)
	}
	return o
}

func trackIssuesToAny(issues []Issue) []interface{} {
	arr := make([]interface{}, 0, len(issues))
	for _, is := range issues {
		arr = append(arr, is.obj())
	}
	return arr
}

func issueFromObj(o map[string]any) Issue {
	is := Issue{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "code":
			is.Code = core.Str(v)
		case "level":
			is.Level = core.Str(v)
		case "detail":
			is.Detail = core.Str(v)
		case "fix":
			is.Fix = core.Str(v)
		default:
			is.Extra[k] = v
		}
	}
	return is
}

func (is Issue) obj() map[string]any {
	o := map[string]any{}
	for k, v := range is.Extra {
		o[k] = v
	}
	if is.Code != "" {
		o["code"] = is.Code
	}
	if is.Level != "" {
		o["level"] = is.Level
	}
	if is.Detail != "" {
		o["detail"] = is.Detail
	}
	if is.Fix != "" {
		o["fix"] = is.Fix
	}
	return o
}

// TracksToObj 把类型化曲目批量转回 map[string]any；只用于持久化/旧接口边界。
func TracksToObj(tracks []Track) []map[string]any {
	out := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, t.Obj())
	}
	return out
}

// TracksFromObj 把旧记录批量转成类型化曲目；未知字段进入 Extra。
func TracksFromObj(objs []map[string]any) []Track {
	out := make([]Track, 0, len(objs))
	for _, o := range objs {
		out = append(out, trackFromObj(o))
	}
	return out
}

// ObjExact 与 Obj 现在等价：Track 只有一套 typed 字段 + Extra 表示，
// 不再保留隐藏的 raw 副本；保留方法名兼容既有调用方。
func (t Track) ObjExact(readOnly ...bool) map[string]any {
	return t.Obj(readOnly...)
}

// putTrackVerifyObj 把核对结论写进输出 map；空结构体等价于没有结论，
// 同时清掉 raw 里可能残留的空 verify:{}，保持旧 omitempty 语义。
func putTrackVerifyObj(o map[string]any, verify *TrackVerify) {
	if verify == nil {
		// Verify 为空说明原始 verify 缺失、空对象或非法非对象值；统一从输出
		// 删除，避免 raw 里的 verify:null/"bad" 绕过 MarshalJSON 的归一。
		delete(o, "verify")
		return
	}
	if vm := verify.obj(); len(vm) > 0 {
		o["verify"] = vm
	} else {
		delete(o, "verify")
	}
}

// trackVerifyFromObj 把旧 map 形态的核对结论解析成结构体。
func trackVerifyFromObj(o map[string]any) *TrackVerify {
	if len(o) == 0 {
		return nil
	}
	v := &TrackVerify{}
	for k, raw := range o {
		switch k {
		case "status":
			v.Status = core.Str(raw)
			v.present |= trackVerifyStatus
		case "sim":
			v.Sim = core.NumOr(raw, 0)
			v.present |= trackVerifySim
		case "source":
			v.Source = core.Str(raw)
			v.present |= trackVerifySource
		case "detail":
			v.Detail = core.Str(raw)
			v.present |= trackVerifyDetail
		case "at":
			v.At = int64(core.NumOr(raw, 0))
			v.present |= trackVerifyAt
		case "rules":
			v.Rules = core.Str(raw)
			v.present |= trackVerifyRules
		case "sig":
			v.Sig = core.Str(raw)
			v.present |= trackVerifySig
		default:
			if v.Extra == nil {
				v.Extra = map[string]any{}
			}
			v.Extra[k] = raw
		}
	}
	return v
}

// obj 转回 map[string]any；Extra 先铺底，已知字段覆盖。
func (v *TrackVerify) obj() map[string]any {
	if v == nil {
		return nil
	}
	o := map[string]any{}
	for k, raw := range v.Extra {
		o[k] = raw
	}
	if v.present&trackVerifyStatus != 0 || v.Status != "" {
		o["status"] = v.Status
	}
	if v.present&trackVerifySim != 0 || v.Sim != 0 {
		o["sim"] = v.Sim
	}
	if v.present&trackVerifySource != 0 || v.Source != "" {
		o["source"] = v.Source
	}
	if v.present&trackVerifyDetail != 0 || v.Detail != "" {
		o["detail"] = v.Detail
	}
	if v.present&trackVerifyAt != 0 || v.At != 0 {
		o["at"] = v.At
	}
	if v.present&trackVerifyRules != 0 || v.Rules != "" {
		o["rules"] = v.Rules
	}
	if v.present&trackVerifySig != 0 || v.Sig != "" {
		o["sig"] = v.Sig
	}
	return o
}

// LibraryFromObj 把整库 map 转成类型化快照；未知顶层键进 Extra。
func LibraryFromObj(o map[string]any) *Library {
	lib := &Library{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "tracks":
			lib.Tracks = tracksFromIndex(v)
		case "albums":
			lib.Albums = albumsFromIndex(v)
		case "album_meta":
			lib.AlbumMeta = albumsFromIndex(v)
		case "stats":
			if m, ok := v.(map[string]any); ok {
				lib.Stats = core.CopyObj(m)
			} else {
				lib.Extra[k] = v
			}
		case "orphans":
			lib.Orphans = OrphansFromAny(v)
		case "updated":
			lib.Updated = int64(core.NumOr(v, 0))
		case "rev":
			lib.Rev = int64(core.NumOr(v, 0))
		default:
			lib.Extra[k] = v
		}
	}
	return lib
}

func tracksFromIndex(v interface{}) map[string]Track {
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]Track, len(tbl))
	for key, rv := range tbl {
		rec, ok := rv.(map[string]any)
		if !ok {
			// 结构异常条目保留为空 Track，不让 Obj() 静默丢键；
			// 正常路径在 Load 校验阶段就会拒绝这类库。
			out[key] = Track{ID: key}
			continue
		}
		out[key] = trackFromObj(rec)
	}
	return out
}

func albumsFromIndex(v interface{}) map[string]Album {
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]Album, len(tbl))
	for id, rv := range tbl {
		rec, ok := rv.(map[string]any)
		if !ok {
			out[id] = Album{Extra: map[string]any{}}
			continue
		}
		out[id] = albumFromObj(rec)
	}
	return out
}

// AlbumFromObj 把一条专辑元数据记录转成 Album；未知字段进 Extra。
func AlbumFromObj(o map[string]any) Album {
	return albumFromObj(o)
}

func albumFromObj(o map[string]any) Album {
	a := Album{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "name":
			a.Name = core.Str(v)
		case "artist":
			a.Artist = core.Str(v)
		case "year":
			// 历史库里有把年份存成字符串的记录（"2005"）；能解析成数字的
			// 归一成 int，不能解析的原样留在 Extra 里，ObjExact 不能把它当 0 删掉。
			switch y := v.(type) {
			case float64, float32, int, int64, int32, uint, uint64, uint32:
				a.Year = int(core.NumOr(y, 0))
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(y)); err == nil {
					a.Year = n
				} else if s := strings.TrimSpace(y); s != "" {
					a.Extra["year"] = v
				}
			default:
				a.Year = int(core.NumOr(v, 0))
			}
		case "source":
			a.Source = core.Str(v)
		case "id":
			a.PlatformID = core.Str(v)
		case "manual":
			a.Manual = core.Truthy(v)
		case "tag_locked":
			a.TagLocked = core.Truthy(v)
		case "tag_lock_reason":
			a.TagLockReason = core.Str(v)
		case "ts":
			a.UpdatedAt = int64(core.NumOr(v, 0))
		default:
			a.Extra[k] = v
		}
	}
	return a
}

// Obj 转回一条专辑元数据记录；Extra 先铺底，已知字段覆盖。
func (a Album) Obj() map[string]any {
	return a.obj()
}

func (a Album) obj() map[string]any {
	o := map[string]any{}
	for k, v := range a.Extra {
		o[k] = v
	}
	putStr := func(k, v string) {
		if v != "" {
			o[k] = v
		}
	}
	putStr("name", a.Name)
	putStr("artist", a.Artist)
	putStr("source", a.Source)
	putStr("id", a.PlatformID)
	putStr("tag_lock_reason", a.TagLockReason)
	if a.Year != 0 {
		o["year"] = a.Year
	}
	if a.Manual {
		o["manual"] = true
	}
	if a.TagLocked {
		o["tag_locked"] = true
	}
	if a.UpdatedAt != 0 {
		o["ts"] = a.UpdatedAt
	}
	return o
}

// ObjExact 与 Obj 等价：Album 只有 typed 字段 + Extra，不再保留隐藏 raw 副本。
func (a Album) ObjExact() map[string]any {
	return a.obj()
}

func (a Album) objExact() map[string]any {
	return a.obj()
}

// Obj 把整库快照转回 map 形式（JSON/SQLite codec 边界使用）。
func (l *Library) Obj() map[string]any {
	if l == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range l.Extra {
		out[k] = v
	}
	tracks := make(map[string]any, len(l.Tracks))
	for key, t := range l.Tracks {
		// ObjExact 在保留 Extra/未知字段的同时，清掉 typed 已置空的旧 raw 键，
		// 避免整库 JSON 落盘时旧值复活。
		tracks[key] = t.ObjExact()
	}
	out["tracks"] = tracks
	if l.Albums != nil {
		out["albums"] = albumsToIndex(l.Albums)
	}
	if l.AlbumMeta != nil {
		out["album_meta"] = albumsToIndex(l.AlbumMeta)
	}
	if l.Stats != nil {
		out["stats"] = core.CopyObj(l.Stats)
	}
	if l.Orphans != nil {
		list := make([]interface{}, len(l.Orphans))
		for i, p := range l.Orphans {
			list[i] = p
		}
		out["orphans"] = list
	}
	if l.Updated != 0 {
		out["updated"] = l.Updated
	}
	if l.Rev != 0 {
		out["rev"] = l.Rev
	}
	return out
}

func albumsToIndex(tbl map[string]Album) map[string]any {
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = a.objExact()
	}
	return out
}
