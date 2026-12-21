package app

// 整理工作台的批量标签写入：路径/格式校验、封面解码、逐首写入与失败记账。
// 只处理「待整理」目录内的文件；入库账本里的曲目刷新索引仍由调用方负责。

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const MaxOrganizeTagBatch = 500

type OrganizeTagBatch struct {
	Updates map[string]string
	Cover   []byte
}

type OrganizeTagBatchResult struct {
	Updated int
	Failed  int
	Errors  []string
	Items   []core.Obj
}

func OrganizeTagBatchList(raw interface{}) (string, []string, *TagEditFail) {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	if inbox == "" {
		return "", nil, &TagEditFail{Code: "organize_inbox_unset", Msg: "待整理目录未设置", Status: 400}
	}
	srcs := core.ParseStringList(raw)
	if len(srcs) == 0 {
		return "", nil, &TagEditFail{Code: "organize_srcs_missing", Msg: "缺少要修改的文件", Status: 400}
	}
	if len(srcs) > MaxOrganizeTagBatch {
		return "", nil, &TagEditFail{Code: "batch_too_large", Msg: "一次最多批量修改 " + strconv.Itoa(MaxOrganizeTagBatch) + " 首",
			Params: core.Obj{"max": MaxOrganizeTagBatch}, Status: 400}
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

func OrganizeTagBatchFrom(body core.Obj) (OrganizeTagBatch, *TagEditFail) {
	tb := OrganizeTagBatch{Updates: map[string]string{}}
	for _, k := range []string{"artist", "album_artist", "album", "year", "disc", "genre"} {
		if v, ok := body[k]; ok {
			if s := strings.TrimSpace(core.Str(v)); s != "" {
				tb.Updates[k] = s
			}
		}
	}
	raw := strings.TrimSpace(core.Str(body["cover_data"]))
	if len(tb.Updates) == 0 && raw == "" {
		return tb, &TagEditFail{Code: "organize_tags_empty", Msg: "没有要写入的标签", Status: 400}
	}
	if raw == "" {
		return tb, nil
	}
	cover, fail := OrganizeTagBatchCover(raw)
	if fail != nil {
		return tb, fail
	}
	tb.Cover = cover
	return tb, nil
}

func OrganizeTagBatchCover(raw string) ([]byte, *TagEditFail) {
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
			Params: core.Obj{"detail": err.Error(), "detail_code": "cover_decode_failed"}, Status: 400}
	}
	return norm, nil
}

func ApplyOrganizeTagBatch(inbox string, srcs []string, tb OrganizeTagBatch) (OrganizeTagBatchResult, *TagEditFail) {
	clean := make([]string, 0, len(srcs))
	for _, src := range srcs {
		if fail := organizeTagBatchOne(inbox, src); fail != nil {
			return OrganizeTagBatchResult{}, fail
		}
		clean = append(clean, src)
	}
	if len(clean) == 0 {
		return OrganizeTagBatchResult{}, &TagEditFail{Code: "organize_files_empty", Msg: "没有可修改的文件", Status: 400}
	}
	res := OrganizeTagBatchResult{Errors: []string{}, Items: []core.Obj{}}
	for _, src := range clean {
		var err error
		if len(tb.Cover) > 0 {
			err = media.WriteAudioTagsWithCover(src, tb.Updates, tb.Cover, nil, false)
		} else {
			err = media.WriteAudioTags(src, tb.Updates, nil, false)
		}
		if err != nil {
			name := filepath.Base(src)
			detail := tagDetail(err)
			detail["name"] = name
			res.Errors = append(res.Errors, name+"："+err.Error())
			res.Items = append(res.Items, core.Obj{
				"error_code": "batch_tag_write_failed",
				"params":     detail,
				"error":      name + "：" + err.Error(),
			})
			continue
		}
		res.Updated++
	}
	res.Failed = len(res.Errors)
	return res, nil
}

func organizeTagBatchOne(inbox, src string) *TagEditFail {
	base := filepath.Base(src)
	if !PathWithin(inbox, src) {
		return &TagEditFail{Code: "batch_outside_unsorted", Msg: "批量改标签只允许待整理目录里的文件：" + base,
			Params: core.Obj{"name": base}, Status: 400}
	}
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		return &TagEditFail{Code: "file_not_regular", Msg: "文件不存在或不是普通文件：" + base,
			Params: core.Obj{"name": base}, Status: 400}
	}
	if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
		return &TagEditFail{Code: "unsupported_audio_format", Msg: "不是支持的音频格式：" + base,
			Params: core.Obj{"name": base}, Status: 400}
	}
	return nil
}
