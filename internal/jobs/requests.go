package jobs

// 后台任务启动命令：由 HTTP 层从请求体解析后传入，避免 jobs 包公开面继续扩散 map[string]any。

import (
	"encoding/json"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// RequestParams 是任务启动时保存的原始请求字段集合，供“继续任务/重试失败项”
// 复用同一组选项。不同任务族字段不同，因此保持 map 形态；它不进入对外任务
// 快照，前端不会看到内部参数与路径。
type RequestParams map[string]any

// ResolveRequest 是自动匹配专辑任务的入参。
type ResolveRequest struct {
	AlbumIDs []string `json:"album_ids"`
	Force    bool     `json:"force"`
}

// AlbumVersionsRequest 是专辑版本查询任务的入参。
type AlbumVersionsRequest struct {
	AlbumID   string `json:"album_id"`
	AlbumName string `json:"album_name"`
	Artist    string `json:"artist"`
	Platforms string `json:"platforms"`
}

// CandidatesRequest 是歌词候选检索任务的入参；空字段回退到曲目标签。
type CandidatesRequest struct {
	TrackID string `json:"track_id"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Album   string `json:"album,omitempty"`
	Sources string `json:"sources,omitempty"`
}

// AlbumPreviewRequest 是整张专辑下载预览任务的入参。
type AlbumPreviewRequest struct {
	AlbumID  string `json:"album_id"`
	ForceAll bool   `json:"force_all"`
}

// VerifyRequest 是歌词核对任务的入参。
// HasIDs 记录请求里是否显式给了 ids（包括空数组），用于区分「没选曲目」与
// 「选了但曲目已不在曲库」。
type VerifyRequest struct {
	AlbumIDs []string `json:"album_ids"`
	IDs      []string `json:"ids"`
	HasIDs   bool     `json:"-"`
	Full     bool     `json:"full"`
}

// QuickFixRequest 是一键批量修复任务的入参。
type QuickFixRequest struct {
	Codes     []string `json:"codes"`
	Code      string   `json:"code"`
	AlbumIDs  []string `json:"album_ids"`
	ArtistIDs []string `json:"artist_ids"`
	IDs       []string `json:"ids"`
	DryRun    *bool    `json:"dry_run,omitempty"`
	Zh        string   `json:"zh,omitempty"`
	ZhConvert bool     `json:"zh_convert,omitempty"`
	Bi        string   `json:"bi,omitempty"`
	FillMeta  *bool    `json:"fill_meta,omitempty"`
}

func (req ResolveRequest) rawRequest() RequestParams {
	return RequestParams{"album_ids": core.ToAnySlice(req.AlbumIDs), "force": req.Force}
}

// FixRequest 是修复任务的入参。
// HasIDs 区分「请求未给 ids」与「显式给空 ids」；DryRun 为 nil 时沿用默认
// true（只预览），显式 false 才真正写盘。
type FixRequest struct {
	IDs          []string `json:"ids,omitempty"`
	HasIDs       bool     `json:"-"`
	Actions      []string `json:"actions,omitempty"`
	ForceActions []string `json:"force_actions,omitempty"`
	DryRun       *bool    `json:"dry_run,omitempty"`
	Overwrite    bool     `json:"overwrite,omitempty"`
	Force        bool     `json:"force,omitempty"`
	Zh           string   `json:"zh,omitempty"`
	ZhConvert    bool     `json:"zh_convert,omitempty"`
	Bi           string   `json:"bi,omitempty"`
	FillMeta     *bool    `json:"fill_meta,omitempty"`
}

// DownloadRequest 是匹配/下载歌词任务的入参。
// HasIDs 区分请求缺省 ids 与显式空列表；Overwrite 是旧版等价于 mode=all 的开关。
type DownloadRequest struct {
	IDs          []string `json:"ids,omitempty"`
	AlbumIDs     []string `json:"album_ids,omitempty"`
	OverwriteIDs []string `json:"overwrite_ids,omitempty"`
	HasIDs       bool     `json:"-"`
	DryRun       bool     `json:"dry_run,omitempty"`
	Overwrite    bool     `json:"overwrite,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	ForceManual  bool     `json:"force_manual,omitempty"`
	Zh           string   `json:"zh,omitempty"`
	ZhConvert    bool     `json:"zh_convert,omitempty"`
	Bi           string   `json:"bi,omitempty"`
	FillMeta     *bool    `json:"fill_meta,omitempty"`
}

func (req FixRequest) rawRequest() RequestParams {
	out := RequestParams{}
	if req.HasIDs || len(req.IDs) > 0 {
		out["ids"] = core.ToAnySlice(req.IDs)
	}
	if len(req.Actions) > 0 {
		out["actions"] = core.ToAnySlice(req.Actions)
	}
	if len(req.ForceActions) > 0 {
		out["force_actions"] = core.ToAnySlice(req.ForceActions)
	}
	if req.DryRun != nil {
		out["dry_run"] = *req.DryRun
	}
	if req.Overwrite {
		out["overwrite"] = true
	}
	if req.Force {
		out["force"] = true
	}
	appendLyricRaw(out, req.Zh, req.ZhConvert, req.Bi, req.FillMeta)
	return out
}

func (req DownloadRequest) normalizedMode() string {
	mode := req.Mode
	if req.Overwrite {
		mode = "all"
	}
	switch mode {
	case "selected", "all":
		return mode
	default:
		return "missing"
	}
}

func (req DownloadRequest) rawRequest() RequestParams {
	out := RequestParams{"mode": req.normalizedMode()}
	if req.HasIDs || len(req.IDs) > 0 {
		out["ids"] = core.ToAnySlice(req.IDs)
	}
	if len(req.AlbumIDs) > 0 {
		out["album_ids"] = core.ToAnySlice(req.AlbumIDs)
	}
	if len(req.OverwriteIDs) > 0 {
		out["overwrite_ids"] = core.ToAnySlice(req.OverwriteIDs)
	}
	if req.DryRun {
		out["dry_run"] = true
	}
	if req.ForceManual {
		out["force_manual"] = true
	}
	appendLyricRaw(out, req.Zh, req.ZhConvert, req.Bi, req.FillMeta)
	return out
}

func appendLyricRaw(out RequestParams, zh string, zhConvert bool, bi string, fillMeta *bool) {
	if zh != "" {
		out["zh"] = zh
	}
	if zhConvert {
		out["zh_convert"] = true
	}
	if bi != "" {
		out["bi"] = bi
	}
	if fillMeta != nil {
		out["fill_meta"] = *fillMeta
	}
}

func fixRequestFromRaw(raw RequestParams) FixRequest {
	req := FixRequest{
		IDs:          parseStringList(raw["ids"]),
		HasIDs:       raw["ids"] != nil,
		Actions:      parseStringList(raw["actions"]),
		ForceActions: parseStringList(raw["force_actions"]),
		Overwrite:    boolOf(raw["overwrite"]),
		Force:        boolOf(raw["force"]),
		Zh:           core.Str(raw["zh"]),
		ZhConvert:    boolOf(raw["zh_convert"]),
		Bi:           core.Str(raw["bi"]),
	}
	if b, ok := raw["dry_run"].(bool); ok {
		req.DryRun = &b
	}
	if b, ok := raw["fill_meta"].(bool); ok {
		req.FillMeta = &b
	}
	return req
}

func autoRequestFromRaw(raw RequestParams) AutoRequest {
	req := AutoRequest{
		AlbumIDs:  parseStringList(raw["album_ids"]),
		IDs:       parseStringList(raw["ids"]),
		Full:      boolOf(raw["full"]),
		DryRun:    boolOf(raw["dry_run"]),
		Zh:        core.Str(raw["zh"]),
		ZhConvert: boolOf(raw["zh_convert"]),
		Bi:        core.Str(raw["bi"]),
		Title:     core.Str(raw["title"]),
		TitleCode: core.Str(raw["title_code"]),
	}
	req.Download = boolOption(raw, "download")
	req.LocalFix = boolOption(raw, "local_fix")
	req.TagFix = boolOption(raw, "tag_fix")
	req.AlbumMatch = boolOption(raw, "album_match")
	req.Instrumental = boolOption(raw, "instrumental")
	req.FillMeta = boolOption(raw, "fill_meta")
	var titleParams model.NoteParams
	switch params := raw["title_params"].(type) {
	case map[string]any:
		titleParams = model.NoteParams(params)
	case model.NoteParams:
		titleParams = params
	}
	if len(titleParams) > 0 {
		if encoded, err := json.Marshal(titleParams); err == nil {
			req.TitleParams = encoded
		}
	}
	return req
}

// AutoRequest 是全自动整理任务的入参。
// Download/LocalFix/TagFix/AlbumMatch/Instrumental/FillMeta 为 nil 时沿用
// 原有默认值（true；TagFix 取配置里的 tag_write），显式 false 才会关闭；
// TitleParams 保持原始 JSON 对象，供任务标题参数快照与重试使用。
type AutoRequest struct {
	AlbumIDs     []string        `json:"album_ids,omitempty"`
	IDs          []string        `json:"ids,omitempty"`
	Full         bool            `json:"full,omitempty"`
	DryRun       bool            `json:"dry_run,omitempty"`
	Download     *bool           `json:"download,omitempty"`
	LocalFix     *bool           `json:"local_fix,omitempty"`
	TagFix       *bool           `json:"tag_fix,omitempty"`
	AlbumMatch   *bool           `json:"album_match,omitempty"`
	Instrumental *bool           `json:"instrumental,omitempty"`
	Zh           string          `json:"zh,omitempty"`
	ZhConvert    bool            `json:"zh_convert,omitempty"`
	Bi           string          `json:"bi,omitempty"`
	FillMeta     *bool           `json:"fill_meta,omitempty"`
	Title        string          `json:"title,omitempty"`
	TitleCode    string          `json:"title_code,omitempty"`
	TitleParams  json.RawMessage `json:"title_params,omitempty"`
	// SuppressNotify 为 true 时任务结束不发任务通知：实时监控按 max_batch
	// 分批时每批都建独立任务，由外层全部结束后汇总发一条，避免一次事件连发多封。
	SuppressNotify bool `json:"-"`
}

func (req AutoRequest) rawRequest() RequestParams {
	out := RequestParams{}
	if len(req.AlbumIDs) > 0 {
		out["album_ids"] = core.ToAnySlice(req.AlbumIDs)
	}
	if len(req.IDs) > 0 {
		out["ids"] = core.ToAnySlice(req.IDs)
	}
	if req.Full {
		out["full"] = true
	}
	if req.DryRun {
		out["dry_run"] = true
	}
	appendBoolOption(out, "download", req.Download)
	appendBoolOption(out, "local_fix", req.LocalFix)
	appendBoolOption(out, "tag_fix", req.TagFix)
	appendBoolOption(out, "album_match", req.AlbumMatch)
	appendBoolOption(out, "instrumental", req.Instrumental)
	appendLyricRaw(out, req.Zh, req.ZhConvert, req.Bi, req.FillMeta)
	if req.Title != "" {
		out["title"] = req.Title
	}
	if req.TitleCode != "" {
		out["title_code"] = req.TitleCode
	}
	if params := decodeRawObject(req.TitleParams); len(params) > 0 {
		out["title_params"] = params
	}
	return out
}

func autoTitleParams(params model.NoteParams) json.RawMessage {
	if len(params) == 0 {
		return nil
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil
	}
	return encoded
}

func decodeRawObject(raw json.RawMessage) model.NoteParams {
	if len(raw) == 0 {
		return nil
	}
	var out model.NoteParams
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func boolOption(raw RequestParams, key string) *bool {
	if b, ok := raw[key].(bool); ok {
		return &b
	}
	return nil
}

func boolOptionValue(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func appendBoolOption(out RequestParams, key string, v *bool) {
	if v != nil {
		out[key] = *v
	}
}

func boolRef(v bool) *bool { return &v }

func downloadRequestFromRaw(raw RequestParams) DownloadRequest {
	req := DownloadRequest{
		IDs:          parseStringList(raw["ids"]),
		AlbumIDs:     parseStringList(raw["album_ids"]),
		OverwriteIDs: parseStringList(raw["overwrite_ids"]),
		HasIDs:       raw["ids"] != nil,
		DryRun:       boolOf(raw["dry_run"]),
		Overwrite:    boolOf(raw["overwrite"]),
		Mode:         core.Str(raw["mode"]),
		ForceManual:  boolOf(raw["force_manual"]),
		Zh:           core.Str(raw["zh"]),
		ZhConvert:    boolOf(raw["zh_convert"]),
		Bi:           core.Str(raw["bi"]),
	}
	if b, ok := raw["fill_meta"].(bool); ok {
		req.FillMeta = &b
	}
	return req
}
