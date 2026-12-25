package httpapi

// CUE 与「待整理改标签」这三组 handler 此前只有 18～24% 覆盖：它们全部写在
// 参数校验、路径白名单、任务槽位抢占地带，人工点一遍也只能走到其中一两条。
// 这些分支错了就是「库外文件被改名」或「两个任务同时写同一目录」。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const singleFileCue = `PERFORMER "周杰伦"
TITLE "叶惠美"
FILE "整轨.wav" WAVE
  TRACK 01 AUDIO
    TITLE "以父之名"
    PERFORMER "周杰伦"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "晴天"
    INDEX 01 03:20:00
`

const multiFileCue = `PERFORMER "周杰伦"
TITLE "叶惠美"
FILE "01.wav" WAVE
  TRACK 01 AUDIO
    TITLE "以父之名"
    INDEX 01 00:00:00
FILE "02.wav" WAVE
  TRACK 02 AUDIO
    TITLE "晴天"
    INDEX 01 00:00:00
`

// cueEnv 建一个「待整理目录 == 音乐目录」的最小环境，返回该目录。
func cueEnv(t *testing.T, inbox bool) string {
	t.Helper()
	httpapiEnv(t)
	dir := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{dir}
	if inbox {
		cfg["organize"] = map[string]any{"inbox": dir, "root": dir}
	}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	return dir
}

func writeCue(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func postJSONBody(t *testing.T, body map[string]any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 非管理员网关用户：能登录（已认证），但写操作必须 403。
func serveViewer(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(http.MethodPost, path, nil)
	} else {
		r = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Trim-Userid", "1001")
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true)))
	return rec
}

// CUE 分割：方法、只读访客、缺参数、库外路径、文件不存在、解析失败、
// 多 FILE 写法、任务槽位被占、输出目录越界，逐条钉住 code。
func TestHandleCueSplitRejections(t *testing.T) {
	dir := cueEnv(t, true)
	audio := filepath.Join(dir, "整轨.wav")
	if err := os.WriteFile(audio, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}

	if rec := serveAdmin(t, http.MethodGet, "/api/cue/split", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应 405，实际 %d", rec.Code)
	}
	if rec := serveViewer(t, "/api/cue/split", `{"cue":"x","audio":"y"}`); rec.Code != http.StatusForbidden {
		t.Errorf("只读访客应 403，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Errorf("code=%q，应为 viewer_forbidden", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("缺路径应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_path_missing" {
		t.Errorf("code=%q，应为 cue_path_missing", code)
	}

	outsideCue := writeCue(t, t.TempDir(), "x.cue", singleFileCue)
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": outsideCue, "audio": audio})); rec.Code != http.StatusForbidden {
		t.Errorf("库外 cue 应 403，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_path_outside_library" {
		t.Errorf("code=%q，应为 cue_path_outside_library", code)
	}

	cuePath := writeCue(t, dir, "专辑.cue", singleFileCue)
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": cuePath, "audio": filepath.Join(dir, "缺.wav")})); rec.Code != http.StatusBadRequest {
		t.Errorf("音频不存在应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_file_not_found" {
		t.Errorf("code=%q，应为 cue_file_not_found", code)
	}

	badCue := writeCue(t, dir, "坏.cue", "这不是 cue 文件")
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": badCue, "audio": audio})); rec.Code != http.StatusBadRequest {
		t.Errorf("解析失败应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_parse_failed" {
		t.Errorf("code=%q，应为 cue_parse_failed", code)
	}

	multi := writeCue(t, dir, "多文件.cue", multiFileCue)
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": multi, "audio": audio})); rec.Code != http.StatusBadRequest {
		t.Errorf("多 FILE 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_multi_file_no_split" {
		t.Errorf("code=%q，应为 cue_multi_file_no_split", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": cuePath, "audio": audio,
			"out_dir": "relative-output"})); rec.Code != http.StatusBadRequest {
		t.Errorf("相对输出目录应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_output_not_absolute" {
		t.Errorf("code=%q，应为 cue_output_not_absolute", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/cue/split",
		postJSONBody(t, map[string]any{"cue": cuePath, "audio": audio,
			"out_dir": filepath.Join(t.TempDir(), "库外")})); rec.Code != http.StatusForbidden {
		t.Errorf("输出目录越界应 403，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_output_outside_library" {
		t.Errorf("code=%q，应为 cue_output_outside_library", code)
	}

	// 槽位被扫描任务占住：默认输出目录（待整理目录/专辑名）要算出来，
	// 但抢不到槽位必须 409，且不能在待整理目录里留下空壳。
	jobs.ScanJobBusy.Store(true)
	defer jobs.ScanJobBusy.Store(false)
	before, _ := os.ReadDir(dir)
	rec := serveAdmin(t, http.MethodPost, "/api/cue/split", postJSONBody(t, map[string]any{"cue": cuePath, "audio": audio}))
	if rec.Code != http.StatusConflict {
		t.Fatalf("槽位被占应 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "cue_busy" {
		t.Errorf("code=%q，应为 cue_busy", code)
	}
	after, _ := os.ReadDir(dir)
	if len(after) != len(before) {
		t.Fatalf("抢槽位失败不该创建输出目录：%d → %d", len(before), len(after))
	}
}

// CUE 补标签：只接受「一轨一个文件」的 cue，其余一律拒；槽位被占 409。
func TestHandleCueTagRejections(t *testing.T) {
	dir := cueEnv(t, true)
	single := writeCue(t, dir, "单文件.cue", singleFileCue)
	multi := writeCue(t, dir, "多文件.cue", multiFileCue)

	if rec := serveAdmin(t, http.MethodGet, "/api/cue/tag", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应 405，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("缺 cue 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_path_missing" {
		t.Errorf("code=%q，应为 cue_path_missing", code)
	}

	outside := writeCue(t, t.TempDir(), "x.cue", multiFileCue)
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag",
		postJSONBody(t, map[string]any{"cue": outside})); rec.Code != http.StatusForbidden {
		t.Errorf("库外 cue 应 403，实际 %d", rec.Code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag",
		postJSONBody(t, map[string]any{"cue": filepath.Join(dir, "缺.cue")})); rec.Code != http.StatusBadRequest {
		t.Errorf("文件不存在应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_file_not_found" {
		t.Errorf("code=%q，应为 cue_file_not_found", code)
	}

	bad := writeCue(t, dir, "坏.cue", "不是 cue")
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag",
		postJSONBody(t, map[string]any{"cue": bad})); rec.Code != http.StatusBadRequest {
		t.Errorf("解析失败应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_parse_failed" {
		t.Errorf("code=%q，应为 cue_parse_failed", code)
	}

	// 单 FILE（多轨）写法不该走补标签：那应当用分割。
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag",
		postJSONBody(t, map[string]any{"cue": single})); rec.Code != http.StatusBadRequest {
		t.Errorf("单 FILE 多轨应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_not_multi_file" {
		t.Errorf("code=%q，应为 cue_not_multi_file", code)
	}

	jobs.ScanJobBusy.Store(true)
	defer jobs.ScanJobBusy.Store(false)
	if rec := serveAdmin(t, http.MethodPost, "/api/cue/tag",
		postJSONBody(t, map[string]any{"cue": multi})); rec.Code != http.StatusConflict {
		t.Errorf("槽位被占应 409，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "cue_busy" {
		t.Errorf("code=%q，应为 cue_busy", code)
	}
}

// 单文件改标签：只允许待整理目录里的文件或本应用入库过的目标。
func TestHandleOrganizeTagsRejections(t *testing.T) {
	// 没设待整理目录：先回 organize_inbox_unset。
	dirNoInbox := cueEnv(t, false)
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": filepath.Join(dirNoInbox, "a.mp3"), "title": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("未设待整理目录应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_inbox_unset" {
		t.Errorf("code=%q，应为 organize_inbox_unset", code)
	}

	dir := cueEnv(t, true)
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("缺 src 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "missing_src_path" {
		t.Errorf("code=%q，应为 missing_src_path", code)
	}

	outside := filepath.Join(t.TempDir(), "库外.mp3")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": outside, "title": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("库外路径应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_path_not_allowed" {
		t.Errorf("code=%q，应为 organize_path_not_allowed", code)
	}

	notRegular := filepath.Join(dir, "目录.mp3")
	if err := os.MkdirAll(notRegular, 0o755); err != nil {
		t.Fatal(err)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": notRegular, "title": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("目录应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "file_not_regular" {
		t.Errorf("code=%q，应为 file_not_regular", code)
	}

	txt := filepath.Join(dir, "歌词.txt")
	if err := os.WriteFile(txt, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": txt, "title": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("非音频后缀应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "unsupported_audio_format" {
		t.Errorf("code=%q，应为 unsupported_audio_format", code)
	}

	audio := filepath.Join(dir, "01.flac")
	if err := os.WriteFile(audio, []byte("not really flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": audio})); rec.Code != http.StatusBadRequest {
		t.Errorf("没有要写入的标签应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_tags_empty" {
		t.Errorf("code=%q，应为 organize_tags_empty", code)
	}

	// 写标签失败必须落在 500 + tag_write_failed，并带回具体错误。
	rec := serveAdmin(t, http.MethodPost, "/api/organize/tags",
		postJSONBody(t, map[string]any{"src": audio, "title": "以父之名"}))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("伪 flac 写标签应 500，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "tag_write_failed" {
		t.Errorf("code=%q，应为 tag_write_failed", code)
	}
}

// 批量改标签：目录未设、缺 srcs、超过上限、只换封面却给了坏数据、
// 混入库外路径、空列表，逐条钉住 code。
func TestHandleOrganizeTagsBatchRejections(t *testing.T) {
	dirNoInbox := cueEnv(t, false)
	_ = dirNoInbox
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{"a.mp3"}})); rec.Code != http.StatusBadRequest {
		t.Errorf("未设待整理目录应 400，实际 %d", rec.Code)
	}

	dir := cueEnv(t, true)
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("缺 srcs 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_srcs_missing" {
		t.Errorf("code=%q，应为 organize_srcs_missing", code)
	}

	many := make([]string, 0, maxOrganizeTagBatch+1)
	for i := 0; i <= maxOrganizeTagBatch; i++ {
		many = append(many, filepath.Join(dir, fmt.Sprintf("%03d.mp3", i)))
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": many, "album": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("超上限应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "batch_too_large" {
		t.Errorf("code=%q，应为 batch_too_large", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{filepath.Join(dir, "01.mp3")}, "album": ""})); rec.Code != http.StatusBadRequest {
		t.Errorf("没有可写字段应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_tags_empty" {
		t.Errorf("code=%q，应为 organize_tags_empty", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{filepath.Join(dir, "01.mp3")}, "cover_data": "data:image/png;base64,@@@"})); rec.Code != http.StatusBadRequest {
		t.Errorf("坏 base64 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cover_invalid_base64" {
		t.Errorf("code=%q，应为 cover_invalid_base64", code)
	}

	// base64 合法但不是图片：必须报「无法识别」，不能把字节直接塞进标签。
	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{filepath.Join(dir, "01.mp3")},
			"cover_data": "data:image/png;base64,aGVsbG8="})); rec.Code != http.StatusBadRequest {
		t.Errorf("伪封面应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cover_unrecognized" {
		t.Errorf("code=%q，应为 cover_unrecognized", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{filepath.Join(t.TempDir(), "库外.mp3")}, "album": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("库外路径应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "batch_outside_unsorted" {
		t.Errorf("code=%q，应为 batch_outside_unsorted", code)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/organize/tags/batch",
		postJSONBody(t, map[string]any{"srcs": []string{"", "  "}, "album": "x"})); rec.Code != http.StatusBadRequest {
		t.Errorf("空文件列表应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "organize_files_empty" {
		t.Errorf("code=%q，应为 organize_files_empty", code)
	}
}
