package codec

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TrackRecord 是曲目唯一的持久化聚合。
//
// 当前过渡期组合 model.Track 承载字段形状（300 处 Track 字面量保持不变），
// 但 JSON/SQLite 的编解码、出现位、Extra 透传、合并与克隆都收口在本包；
// model 根包不再持有任何编解码实现。R5 字段分组后 TrackRecord 将改为
// 显式组合 library.Track 与状态值，同时保持本包公开入口不变。
type TrackRecord struct {
	model.Track
}

// FromTrack 把领域层曲目包装为持久化聚合记录。
func FromTrack(t model.Track) TrackRecord { return TrackRecord{Track: t} }

// Model 返回持久化聚合中的领域层字段容器。
func (r TrackRecord) Model() model.Track { return r.Track }

// Clone 返回持久化聚合的深拷贝。
func (r TrackRecord) Clone() TrackRecord { return FromTrack(r.Track.Clone()) }

// Obj 输出历史 JSON/SQLite 形状的字段映射。
func (r TrackRecord) Obj(readOnly ...bool) map[string]any {
	return TrackObj(r.Track, readOnly...)
}

// MarshalJSON 保留字段顺序快路径；存在扩展原始键/人工对象/历史空值键时走 Obj 统一输出。
func (r TrackRecord) MarshalJSON() ([]byte, error) {
	return MarshalTrack(r.Track)
}

// UnmarshalJSON 把自由形态 JSON 解析为持久化聚合记录，空 verify:{} 归一为 nil。
func (r *TrackRecord) UnmarshalJSON(data []byte) error {
	t, err := UnmarshalTrack(data)
	if err != nil {
		return err
	}
	r.Track = t
	return nil
}

// TrackFromObj 把旧 map 记录转成 Track；未知字段进 Extra。
func TrackFromObj(o map[string]any) model.Track {
	return trackFromObj(o)
}

func trackFromObj(o map[string]any) model.Track {
	t := model.Track{}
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
				if t.Extra == nil {
					t.Extra = make(map[string]any)
				}
				t.Extra[k] = v
			}
		}
	}
	return t
}

func issuesFromAny(v any) []model.Issue {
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
	out := make([]model.Issue, 0, len(arr))
	for _, im := range arr {
		out = append(out, issueFromObj(im))
	}
	return out
}

func trackStringField(t *model.Track, k string, v any) bool {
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

// TrackObj 转回 map[string]any；Extra 先铺底，已知字段覆盖。
// 默认深拷贝 raw；传 readOnly=true 时只浅层复制 raw，嵌套容器共享只读数据，
// 供十万级列表骨架构建/落库编码等确认不回写嵌套值的边界使用，调用方不得修改
// 返回值里的嵌套 map/slice。
func TrackObj(t model.Track, readOnly ...bool) map[string]any {
	deep := !(len(readOnly) > 0 && readOnly[0])
	return trackObj(t, deep)
}

func trackObjBase(t model.Track, deep bool) map[string]any {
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

func trackObj(t model.Track, deep bool) map[string]any {
	o := trackObjBase(t, deep)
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
		o["manual"] = manualToMap(t.ManualState)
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

func trackIssuesToAny(issues []model.Issue) []interface{} {
	arr := make([]interface{}, 0, len(issues))
	for _, is := range issues {
		arr = append(arr, issueToMap(is))
	}
	return arr
}

func issueFromObj(o map[string]any) model.Issue {
	is := model.Issue{Extra: map[string]any{}}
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

func issueToMap(is model.Issue) map[string]any {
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
func TracksToObj(tracks []model.Track) []map[string]any {
	out := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, TrackObj(t))
	}
	return out
}

// TracksFromObj 把旧记录批量转成类型化曲目；未知字段进入 Extra。
func TracksFromObj(objs []map[string]any) []model.Track {
	out := make([]model.Track, 0, len(objs))
	for _, o := range objs {
		out = append(out, trackFromObj(o))
	}
	return out
}

// Obj 统一分派 Track/Album/Library 及其指针的旧 map 输出，供过渡期调用方
// 从方法调用平滑迁移到 codec 边界；readOnly 仅对 Track 生效。
func Obj(v any, readOnly ...bool) map[string]any {
	switch x := v.(type) {
	case TrackRecord:
		return x.Obj(readOnly...)
	case *TrackRecord:
		if x == nil {
			return nil
		}
		return x.Obj(readOnly...)
	case model.Track:
		return TrackObj(x, readOnly...)
	case *model.Track:
		if x == nil {
			return nil
		}
		return TrackObj(*x, readOnly...)
	case model.Album:
		return albumObj(x)
	case *model.Album:
		if x == nil {
			return nil
		}
		return albumObj(*x)
	case *model.Library:
		return libraryObj(x)
	case model.Library:
		return libraryObj(&x)
	default:
		return nil
	}
}

// putTrackVerifyObj 把核对结论写进输出 map；空结构体等价于没有结论，
// 同时清掉 raw 里可能残留的空 verify:{}，保持旧 omitempty 语义。
func putTrackVerifyObj(o map[string]any, verify *model.TrackVerify) {
	if verify == nil {
		// Verify 为空说明原始 verify 缺失、空对象或非法非对象值；统一从输出
		// 删除，避免 raw 里的 verify:null/"bad" 绕过 MarshalJSON 的归一。
		delete(o, "verify")
		return
	}
	if vm := verifyToMap(verify); len(vm) > 0 {
		o["verify"] = vm
	} else {
		delete(o, "verify")
	}
}

// MarshalTrack 保留字段顺序快路径；存在扩展原始键/人工对象/历史空值键时走 Obj 统一输出。
func MarshalTrack(t model.Track) ([]byte, error) {
	if t.Verify != nil && len(verifyToMap(t.Verify)) == 0 {
		t.Verify = nil
	}
	hasEmptySlice := (t.Issues != nil && len(t.Issues) == 0) ||
		(t.FixedActions != nil && len(t.FixedActions) == 0) ||
		(t.ArtistFeat != nil && len(t.ArtistFeat) == 0)
	hasIssueExtra := false
	for i := range t.Issues {
		if len(t.Issues[i].Extra) > 0 {
			hasIssueExtra = true
			break
		}
	}
	if len(t.Extra) == 0 && t.ManualState == nil && t.PresenceBits() == 0 && !hasEmptySlice &&
		t.Verify == nil && !hasIssueExtra {
		return json.Marshal(trackJSONOf(t))
	}
	return json.Marshal(trackObj(t, true))
}

// UnmarshalTrack 把自由形态 JSON 走 trackFromObj，空 verify:{} 直接归一成 nil，
// 未知字段保留在 Extra，与曲库读取路径一致。
func UnmarshalTrack(data []byte) (model.Track, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return model.Track{}, err
	}
	if raw == nil {
		return model.Track{}, nil
	}
	return trackFromObj(raw), nil
}

// LibraryFromObj 把整库 map 转成类型化快照；未知顶层键进 Extra。
func LibraryFromObj(o map[string]any) *model.Library {
	lib := &model.Library{Extra: map[string]any{}}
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
			lib.Orphans = model.OrphansFromAny(v)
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

func tracksFromIndex(v interface{}) map[string]model.Track {
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]model.Track, len(tbl))
	for key, rv := range tbl {
		rec, ok := rv.(map[string]any)
		if !ok {
			// 结构异常条目保留为空 Track，不让 Obj() 静默丢键；
			// 正常路径在 Load 校验阶段就会拒绝这类库。
			out[key] = model.Track{ID: key}
			continue
		}
		out[key] = trackFromObj(rec)
	}
	return out
}

func albumsFromIndex(v interface{}) map[string]model.Album {
	tbl, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]model.Album, len(tbl))
	for id, rv := range tbl {
		rec, ok := rv.(map[string]any)
		if !ok {
			out[id] = model.Album{Extra: map[string]any{}}
			continue
		}
		out[id] = albumFromObj(rec)
	}
	return out
}

// AlbumFromObj 把一条专辑元数据记录转成 Album；未知字段进 Extra。
func AlbumFromObj(o map[string]any) model.Album {
	return albumFromObj(o)
}

func albumFromObj(o map[string]any) model.Album {
	a := model.Album{Extra: map[string]any{}}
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

func albumObj(a model.Album) map[string]any {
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

func libraryObj(l *model.Library) map[string]any {
	if l == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range l.Extra {
		out[k] = v
	}
	tracks := make(map[string]any, len(l.Tracks))
	for key, t := range l.Tracks {
		tracks[key] = TrackObj(t)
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

func albumsToIndex(tbl map[string]model.Album) map[string]any {
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = albumObj(a)
	}
	return out
}
