package app

// 整理工作台的批量标签写入：路径/格式校验、封面解码、逐首写入与失败记账。
// 只处理「待整理」目录内的文件；入库账本里的曲目刷新索引仍由调用方负责。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const MaxOrganizeTagBatch = 500

type OrganizeTagBatch struct {
	Updates map[string]string
	Cover   []byte
}

type OrganizeTagBatchResult struct {
	Updated  int
	Failed   int
	Skipped  int
	Errors   []string
	Items    []OrganizeTagBatchErrorItem
	Canceled bool
}

// OrganizeTagBatchErrorItem 是批量写标签失败明细，params 保持旧 JSON 对象协议。
type OrganizeTagBatchErrorItem struct {
	ErrorCode string          `json:"error_code"`
	Params    json.RawMessage `json:"params"`
	Error     string          `json:"error"`
}

func (s *OrganizeService) TagBatchList(raw interface{}) (string, []string, *TagEditFail) {
	return organizeTagBatchList(raw)
}

func organizeTagBatchList(raw interface{}) (string, []string, *TagEditFail) {
	inbox := ""
	if cfg := store.LoadConfigSnapshot(); cfg != nil {
		inbox = strings.TrimSpace(cfg.Organize.Inbox)
	}
	if inbox == "" {
		return "", nil, &TagEditFail{Code: "organize_inbox_unset", Msg: "待整理目录未设置", Status: 400}
	}
	srcs := core.ParseStringList(raw)
	if len(srcs) == 0 {
		return "", nil, &TagEditFail{Code: "organize_srcs_missing", Msg: "缺少要修改的文件", Status: 400}
	}
	if len(srcs) > MaxOrganizeTagBatch {
		return "", nil, &TagEditFail{Code: "batch_too_large", Msg: "一次最多批量修改 " + strconv.Itoa(MaxOrganizeTagBatch) + " 首",
			Params: TagEditFailParams{Max: MaxOrganizeTagBatch}, Status: 400}
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(srcs))
	for _, raw := range srcs {
		src := strings.TrimSpace(raw)
		if src == "" || seen[src] {
			continue
		}
		seen[src] = true
		clean = append(clean, src)
	}
	return inbox, clean, nil
}

// OrganizeTagBatchInput 是批量改标签的表单字段。
type OrganizeTagBatchInput struct {
	Artist      string `json:"artist"`
	AlbumArtist string `json:"album_artist"`
	Album       string `json:"album"`
	Year        string `json:"year"`
	Disc        string `json:"disc"`
	Genre       string `json:"genre"`
	CoverData   string `json:"cover_data"`
}

func (s *OrganizeService) TagBatchFrom(input OrganizeTagBatchInput) (OrganizeTagBatch, *TagEditFail) {
	return organizeTagBatchFrom(input)
}

func organizeTagBatchFrom(input OrganizeTagBatchInput) (OrganizeTagBatch, *TagEditFail) {
	tb := OrganizeTagBatch{Updates: map[string]string{}}
	for k, v := range map[string]string{
		"artist": input.Artist, "album_artist": input.AlbumArtist, "album": input.Album,
		"year": input.Year, "disc": input.Disc, "genre": input.Genre,
	} {
		if s := strings.TrimSpace(v); s != "" {
			tb.Updates[k] = s
		}
	}
	raw := strings.TrimSpace(input.CoverData)
	if len(tb.Updates) == 0 && raw == "" {
		return tb, &TagEditFail{Code: "organize_tags_empty", Msg: "没有要写入的标签", Status: 400}
	}
	if raw == "" {
		return tb, nil
	}
	cover, fail := organizeTagBatchCover(raw)
	if fail != nil {
		return tb, fail
	}
	tb.Cover = cover
	return tb, nil
}

func organizeTagBatchCover(raw string) ([]byte, *TagEditFail) {
	if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
		raw = raw[i+1:]
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, &TagEditFail{Code: "cover_invalid_base64", Msg: "封面数据不是有效的 base64", Status: 400}
	}
	if len(b) == 0 || len(b) > media.CoverEmbedMax {
		return nil, &TagEditFail{Code: "cover_empty", Msg: "封面为空或超过大小上限", Status: 400}
	}
	norm, _, err := media.NormalizeCoverForEmbedding(b)
	if err != nil {
		return nil, &TagEditFail{Code: "cover_unrecognized", Msg: "封面无法识别：" + err.Error(),
			Params: TagEditFailParams{Detail: err.Error(), DetailCode: "cover_decode_failed"}, Status: 400}
	}
	return norm, nil
}

// ApplyTagBatch 更新一组待整理文件的标签。alive 为可选的租约/取消
// 检查回调（手动写入槽位心跳超时后返回 false），失效时中止循环并如实返回
// 已写入与未处理数量，不能继续写盘最后报成功。
func (s *OrganizeService) ApplyTagBatch(ctx context.Context, inbox string, srcs []string, tb OrganizeTagBatch, alive ...func() bool) (OrganizeTagBatchResult, *TagEditFail) {
	if ctx == nil {
		ctx = context.Background()
	}
	isAlive := func() bool {
		fn := firstLeaseAlive(alive)
		return fn == nil || fn()
	}
	res := OrganizeTagBatchResult{Errors: []string{}, Items: []OrganizeTagBatchErrorItem{}}
	inboxPolicy := store.NewRootPolicy([]string{strings.TrimSpace(inbox)})
	clean := make([]string, 0, len(srcs))
	for _, src := range srcs {
		if ctx.Err() != nil || !isAlive() {
			res.Canceled = true
			res.Skipped = len(srcs)
			return res, nil
		}
		if fail := organizeTagBatchOneWithPolicy(inbox, src, inboxPolicy); fail != nil {
			return OrganizeTagBatchResult{}, fail
		}
		clean = append(clean, src)
	}
	if len(clean) == 0 {
		return OrganizeTagBatchResult{}, &TagEditFail{Code: "organize_files_empty", Msg: "没有可修改的文件", Status: 400}
	}
	for i, src := range clean {
		if ctx.Err() != nil || !isAlive() {
			res.Canceled = true
			break
		}
		err := writeOrganizeTagBatchOne(src, tb)
		if err != nil {
			appendOrganizeTagBatchError(&res, src, err)
			if !isAlive() {
				if i+1 < len(clean) {
					res.Canceled = true
				}
				break
			}
			continue
		}
		res.Updated++
		if !isAlive() {
			// 单个大文件在慢盘上写标签耗时可能超过租约上限；写完当前文件后
			// 不再继续碰后面的文件，只有确实还有剩余文件才标记为中止。
			if i+1 < len(clean) {
				res.Canceled = true
			}
			break
		}
	}
	res.Failed = len(res.Errors)
	if res.Canceled {
		res.Skipped = len(srcs) - res.Updated - res.Failed
		if res.Skipped < 0 {
			res.Skipped = 0
		}
	}
	return res, nil
}

func writeOrganizeTagBatchOne(src string, tb OrganizeTagBatch) error {
	if len(tb.Cover) > 0 {
		return media.WriteAudioTagsWithCover(src, tb.Updates, tb.Cover, nil, false)
	}
	return media.WriteAudioTags(src, tb.Updates, nil, false)
}

func appendOrganizeTagBatchError(res *OrganizeTagBatchResult, src string, err error) {
	name := filepath.Base(src)
	detail := tagDetail(err)
	detail.Name = name
	res.Errors = append(res.Errors, name+"："+err.Error())
	res.Items = append(res.Items, OrganizeTagBatchErrorItem{
		ErrorCode: "batch_tag_write_failed",
		Params:    tagParamsJSON(detail),
		Error:     name + "：" + err.Error(),
	})
}

// organizeTagInInbox 判断 src 是否既在词法上的 inbox 内，解析软链后的真实路径
// 也仍在真实 inbox 内。只做 PathWithin 会放行 inbox 里指向外部的软链目录/文件。
func organizeTagInInbox(inbox, src string) bool {
	if strings.TrimSpace(inbox) == "" {
		return false
	}
	return organizeTagInInboxWithPolicy(inbox, src, store.NewRootPolicy([]string{strings.TrimSpace(inbox)}))
}

func organizeTagInInboxWithPolicy(inbox, src string, policy *store.RootPolicy) bool {
	if strings.TrimSpace(inbox) == "" || policy == nil {
		return false
	}
	return pathWithin(inbox, src) && policy.CheckStrict(src).Allow
}

func organizeTagBatchOne(inbox, src string) *TagEditFail {
	policy := store.NewRootPolicy([]string{strings.TrimSpace(inbox)})
	return organizeTagBatchOneWithPolicy(inbox, src, policy)
}

func organizeTagBatchOneWithPolicy(inbox, src string, policy *store.RootPolicy) *TagEditFail {
	base := filepath.Base(src)
	if !organizeTagInInboxWithPolicy(inbox, src, policy) {
		return &TagEditFail{Code: "batch_outside_unsorted", Msg: "批量改标签只允许待整理目录里的文件：" + base,
			Params: TagEditFailParams{Name: base}, Status: 400}
	}
	st, err := os.Lstat(src)
	if err != nil || !st.Mode().IsRegular() {
		return &TagEditFail{Code: "file_not_regular", Msg: "文件不存在或不是普通文件：" + base,
			Params: TagEditFailParams{Name: base}, Status: 400}
	}
	if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
		return &TagEditFail{Code: "unsupported_audio_format", Msg: "不是支持的音频格式：" + base,
			Params: TagEditFailParams{Name: base}, Status: 400}
	}
	return nil
}

// OrganizeTagCommand 修改单个待整理文件或已入库曲目的文本标签。
type OrganizeTagCommand struct {
	Src     string
	Updates map[string]string
	Inbox   string
	// SyncIndex 在已入库曲目写完标签后刷新索引；待整理文件不调用。
	SyncIndex func() error
	// Alive 可选的手动写入租约检查；失效时不再写盘/刷新索引。
	Alive func() bool
}

// OrganizeTagApplyResult 是单条改标签的完成状态。Partial 表示音频标签已写盘，
// 但写入租约在同步曲库索引前失效；调用方应按 200 + partial 返回，不能当成完全未写。
type OrganizeTagApplyResult struct {
	InLibrary bool
	Written   bool
	Partial   bool
	Aborted   string
}

// ApplyTag 校验来源/格式并写标签；返回写盘与索引同步状态。
func (s *OrganizeService) ApplyTag(cmd OrganizeTagCommand) (OrganizeTagApplyResult, *TagEditFail) {
	if cmd.Alive != nil && !cmd.Alive() {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
	}
	src := strings.TrimSpace(cmd.Src)
	if src == "" {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "missing_src_path", Msg: "缺少文件路径"}
	}
	inbox := strings.TrimSpace(cmd.Inbox)
	libTarget := intakeTagTarget(src)
	if inbox == "" && !libTarget {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "organize_inbox_unset", Msg: "待整理目录未设置"}
	}
	inboxPolicy := store.NewRootPolicy([]string{strings.TrimSpace(inbox)})
	if !libTarget && !organizeTagInInboxWithPolicy(inbox, src, inboxPolicy) {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "organize_path_not_allowed",
			Msg: "只允许修改「待整理」目录里的文件，或本应用入库过的曲目"}
	}
	// Lstat 不跟随最后一级软链：父目录是软链的库内专辑仍可正常写，但文件
	// 本身被替换成指向别处的软链时必须拒绝，不能沿软链写穿到目录之外。
	st, err := os.Lstat(src)
	if err != nil || !st.Mode().IsRegular() {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "file_not_regular",
			Msg: "文件不存在或不是普通文件", Params: TagEditFailParams{Name: filepath.Base(src)}}
	}
	if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "unsupported_audio_format",
			Msg: "不是支持的音频格式", Params: TagEditFailParams{Name: filepath.Base(src)}}
	}
	if len(cmd.Updates) == 0 {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 400, Code: "organize_tags_empty", Msg: "没有要写入的标签"}
	}
	if cmd.Alive != nil && !cmd.Alive() {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
	}
	if err := media.WriteAudioTags(src, cmd.Updates, nil, false); err != nil {
		return OrganizeTagApplyResult{}, &TagEditFail{Status: 500, Code: "tag_write_failed",
			Msg: "写标签失败：" + err.Error(), Params: tagDetail(err)}
	}
	if libTarget {
		intake.TouchDst(src)
	}
	res := OrganizeTagApplyResult{InLibrary: libTarget, Written: true}
	if cmd.Alive != nil && !cmd.Alive() {
		// 待整理文件没有索引要同步，写完即成功；库内曲目不能无租约改索引，
		// 返回显式部分完成，与专辑/批量改标签的 200+partial 口径保持一致。
		if libTarget && cmd.SyncIndex != nil {
			res.Partial = true
			res.Aborted = "manual_write_lease_expired"
		}
		return res, nil
	}
	if libTarget && cmd.SyncIndex != nil {
		if err := cmd.SyncIndex(); err != nil {
			return res, &TagEditFail{Status: 500, Code: "tags_saved_index_failed",
				Msg: "标签已写入，但曲库索引保存失败：" + err.Error(), Params: TagEditFailParams{Detail: err.Error(), DetailCode: core.InternalDetailCode}}
		}
	}
	return res, nil
}
