package httpapi

import (
	"testing"
)

func TestQuickFixRequestFromBody(t *testing.T) {
	body := map[string]any{
		"codes":      []interface{}{"a", "b"},
		"code":       "c",
		"album_ids":  []interface{}{"al1"},
		"artist_ids": []interface{}{"ar1"},
		"ids":        []interface{}{"t1", "t2"},
		"dry_run":    false,
		"zh":         "t2s",
		"zh_convert": true,
		"bi":         "inter",
		"fill_meta":  false,
	}
	req := quickFixRequestFromBody(body)
	if len(req.Codes) != 2 || req.Code != "c" || len(req.AlbumIDs) != 1 || len(req.ArtistIDs) != 1 || len(req.IDs) != 2 {
		t.Fatalf("范围/问题码解析不对：%+v", req)
	}
	if req.DryRun == nil || *req.DryRun {
		t.Fatalf("dry_run=false 应保留显式指针：%v", req.DryRun)
	}
	if req.FillMeta == nil || *req.FillMeta {
		t.Fatalf("fill_meta=false 应保留显式指针：%v", req.FillMeta)
	}
	if req.Zh != "t2s" || !req.ZhConvert || req.Bi != "inter" {
		t.Fatalf("歌词选项解析不对：%+v", req)
	}
}

func TestQuickFixRequestFromBodyKeepsAbsentOptionsNil(t *testing.T) {
	req := quickFixRequestFromBody(map[string]any{})
	if req.DryRun != nil || req.FillMeta != nil {
		t.Fatalf("缺省 dry_run/fill_meta 不应硬塞值：%+v", req)
	}
	if req.Zh != "" || req.ZhConvert || req.Bi != "" {
		t.Fatalf("缺省歌词选项应保持零值：%+v", req)
	}
}

func TestVerifyRequestFromBodyDistinguishesExplicitIDs(t *testing.T) {
	none := verifyRequestFromBody(map[string]any{"album_ids": []interface{}{"a1"}})
	if none.HasIDs || len(none.AlbumIDs) != 1 || none.IDs != nil || none.Full {
		t.Fatalf("未给 ids 时 HasIDs 应为 false：%+v", none)
	}
	empty := verifyRequestFromBody(map[string]any{"ids": []interface{}{}, "full": true})
	if !empty.HasIDs || len(empty.IDs) != 0 || !empty.Full {
		t.Fatalf("显式空 ids 应保留 HasIDs=true 且 full=true：%+v", empty)
	}
}

func TestFixRequestFromBodyParsesOptions(t *testing.T) {
	req := fixRequestFromBody(map[string]any{
		"ids":           []interface{}{"t1"},
		"actions":       []interface{}{"to_simplified"},
		"force_actions": []interface{}{"to_traditional"},
		"dry_run":       false,
		"overwrite":     true,
		"force":         true,
		"zh":            "s2t",
		"zh_convert":    true,
		"bi":            "inter",
		"fill_meta":     false,
	})
	if !req.HasIDs || len(req.IDs) != 1 || len(req.Actions) != 1 || len(req.ForceActions) != 1 {
		t.Fatalf("范围/动作解析不对：%+v", req)
	}
	if req.DryRun == nil || *req.DryRun || req.FillMeta == nil || *req.FillMeta {
		t.Fatalf("显式 false 应保留指针：dry_run=%v fill_meta=%v", req.DryRun, req.FillMeta)
	}
	if !req.Overwrite || !req.Force || req.Zh != "s2t" || !req.ZhConvert || req.Bi != "inter" {
		t.Fatalf("选项解析不对：%+v", req)
	}
	blank := fixRequestFromBody(map[string]any{})
	if blank.HasIDs || blank.DryRun != nil || blank.FillMeta != nil {
		t.Fatalf("缺省 ids/dry_run/fill_meta 不应硬塞值：%+v", blank)
	}
}

func TestAutoRequestFromBodyParsesOptions(t *testing.T) {
	req := autoRequestFromBody(map[string]any{
		"ids":          []interface{}{"t1"},
		"album_ids":    []interface{}{"a1"},
		"full":         true,
		"dry_run":      true,
		"download":     false,
		"local_fix":    false,
		"tag_fix":      true,
		"album_match":  false,
		"instrumental": false,
		"zh":           "t2s",
		"zh_convert":   true,
		"bi":           "inter",
		"fill_meta":    false,
		"title":        "自动整理",
		"title_code":   "auto_scrape_job",
		"title_params": map[string]any{"n": 3},
	})
	if len(req.IDs) != 1 || len(req.AlbumIDs) != 1 || !req.Full || !req.DryRun {
		t.Fatalf("范围解析不对：%+v", req)
	}
	if req.Download == nil || *req.Download || req.LocalFix == nil || *req.LocalFix ||
		req.TagFix == nil || !*req.TagFix || req.AlbumMatch == nil || *req.AlbumMatch ||
		req.Instrumental == nil || *req.Instrumental {
		t.Fatalf("布尔选项解析不对：%+v", req)
	}
	if req.Zh != "t2s" || !req.ZhConvert || req.Bi != "inter" || req.FillMeta == nil || *req.FillMeta {
		t.Fatalf("歌词选项解析不对：%+v", req)
	}
	if req.Title != "自动整理" || req.TitleCode != "auto_scrape_job" || len(req.TitleParams) == 0 {
		t.Fatalf("标题字段解析不对：%+v", req)
	}
	blank := autoRequestFromBody(map[string]any{})
	if blank.Download != nil || blank.TagFix != nil || blank.FillMeta != nil {
		t.Fatalf("缺省布尔选项不应硬塞值：%+v", blank)
	}
}

func TestDownloadRequestFromBodyParsesOptions(t *testing.T) {
	req := downloadRequestFromBody(map[string]any{
		"ids":           []interface{}{"t1"},
		"album_ids":     []interface{}{"a1"},
		"overwrite_ids": []interface{}{"t2"},
		"dry_run":       true,
		"overwrite":     true,
		"mode":          "selected",
		"force_manual":  true,
		"zh":            "t2s",
		"zh_convert":    true,
		"bi":            "merge",
		"fill_meta":     false,
	})
	if !req.HasIDs || len(req.IDs) != 1 || len(req.AlbumIDs) != 1 || len(req.OverwriteIDs) != 1 {
		t.Fatalf("范围解析不对：%+v", req)
	}
	if !req.DryRun || !req.Overwrite || req.Mode != "selected" || !req.ForceManual {
		t.Fatalf("下载选项解析不对：%+v", req)
	}
	if req.Zh != "t2s" || !req.ZhConvert || req.Bi != "merge" || req.FillMeta == nil || *req.FillMeta {
		t.Fatalf("歌词选项解析不对：%+v", req)
	}
	blank := downloadRequestFromBody(map[string]any{})
	if blank.HasIDs || blank.FillMeta != nil || blank.Mode != "" {
		t.Fatalf("缺省字段应保持零值：%+v", blank)
	}
}
