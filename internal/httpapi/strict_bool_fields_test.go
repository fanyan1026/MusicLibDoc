package httpapi

import (
	"net/http"
	"testing"
)

// 所有从 JSON body 读取布尔开关的写入口只接受真正的 JSON bool；字符串 "true"/
// "false" 不能再被静默当成 false 或忽略，否则可能把预检变成真实写盘、或让
// delete_source 回落到已保存的 true 而删源文件。
func TestHTTPBoolFieldsRejectNonBool(t *testing.T) {
	httpapiEnv(t)
	cases := []struct {
		name string
		path string
		body string
	}{
		{"candidates dry_run", "/api/candidates/save", `{"track_id":"missing","dry_run":"true"}`},
		{"candidates zh_convert", "/api/candidates/save", `{"track_id":"missing","zh_convert":"true"}`},
		{"candidates fill_meta", "/api/candidates/save", `{"track_id":"missing","fill_meta":"false"}`},
		{"organize run delete_source", "/api/organize/run", `{"delete_source":"false"}`},
		{"organize one delete_source", "/api/organize/one", `{"src":"/a.mp3","dst":"/b.mp3","delete_source":"false"}`},
		{"organize one overwrite", "/api/organize/one", `{"src":"/a.mp3","dst":"/b.mp3","overwrite":"true"}`},
		{"album download preview force_all", "/api/album/download/preview", `{"album_id":"x","force_all":"true"}`},
		{"album name download", "/api/album/name", `{"album_id":"x","download":"true"}`},
		{"albums resolve force", "/api/albums/resolve", `{"album_ids":["x"],"force":"true"}`},
		{"album meta dry_run", "/api/album/meta/edit", `{"album_id":"x","dry_run":"true"}`},
		{"album meta tag_locked", "/api/album/meta/edit", `{"album_id":"x","tag_locked":"true"}`},
		{"album meta has_cover", "/api/album/meta/edit", `{"album_id":"x","has_cover":"true"}`},
		{"tracks tags dry_run", "/api/tracks/tags/edit", `{"dir":"/a","dry_run":"true"}`},
		{"tracks tags has_cover", "/api/tracks/tags/edit", `{"dir":"/a","has_cover":"true"}`},
		{"lossless force", "/api/lossless", `{"force":"true"}`},
		{"region check force", "/api/artist-regions/check", `{"force":"true"}`},
		{"cue split resume", "/api/cue/split", `{"cue":"/a.cue","audio":"/a.flac","resume":"false"}`},
		{"verify full", "/api/verify", `{"full":"true"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveAdmin(t, http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("非布尔字段应 400，实际 %d：%s", rec.Code, rec.Body.String())
			}
			if code := decodeErrCode(t, rec); code != "invalid_bool_field" {
				t.Fatalf("错误码应为 invalid_bool_field，实际 %q", code)
			}
		})
	}
}
