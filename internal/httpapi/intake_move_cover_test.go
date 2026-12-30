package httpapi

// 「最近入库 → 改路径」此前只有 9% 覆盖：它整段都是安全边界（新路径必须在
// 目标库里、扩展名不能变、目标已存在绝不覆盖、账本必须跟得上），
// 每一条错了都是把用户的文件搬到错地方或覆盖掉。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type moveFixture struct {
	root  string
	led   *intake.Ledger
	dst   string // 账本记录的当前位置（已存在的音频）
	track string // 账本记录 id
}

// moveEnv 建一个「目标音乐库 + 一条已落位记录」的环境。
func moveEnv(t *testing.T, rootSet bool) moveFixture {
	t.Helper()
	httpapiEnv(t)
	root := t.TempDir()
	album := filepath.Join(root, "周杰伦", "叶惠美")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(album, "01 以父之名.mp3")
	writeMP3Fixture(t, cur)

	cfg := store.LoadConfig()
	if rootSet {
		cfg["organize"] = map[string]any{"root": root}
	}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开入库账本失败：%v", err)
	}
	e, err := led.Add(intake.Entry{Source: "manual", Src: filepath.Join(t.TempDir(), "源.mp3"), Dst: cur})
	if err != nil {
		t.Fatalf("写账本失败：%v", err)
	}
	return moveFixture{root: root, led: led, dst: cur, track: e.ID}
}

func postMove(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return serveAdmin(t, http.MethodPost, "/api/intake/move", postJSONBody(t, body))
}

func TestHandleIntakeMoveRejections(t *testing.T) {
	fx := moveEnv(t, true)

	if rec := serveAdmin(t, http.MethodGet, "/api/intake/move", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应 405，实际 %d", rec.Code)
	}
	if rec := postMove(t, map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Errorf("缺字段应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_move_fields_missing" {
		t.Errorf("code=%q，应为 intake_move_fields_missing", code)
	}

	if rec := postMove(t, map[string]any{"id": "不存在", "dst": filepath.Join(fx.root, "x.mp3")}); rec.Code != http.StatusNotFound {
		t.Errorf("未知 id 应 404，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_record_not_found" {
		t.Errorf("code=%q，应为 intake_record_not_found", code)
	}

	// 已归档（超过保留期）不再接受改路径。
	if _, err := fx.led.UpdateCheckedParts(fx.track, intake.StatusArchived, "", nil); err != nil {
		t.Fatal(err)
	}
	if rec := postMove(t, map[string]any{"id": fx.track, "dst": filepath.Join(fx.root, "x.mp3")}); rec.Code != http.StatusConflict {
		t.Errorf("已归档应 409，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_record_archived" {
		t.Errorf("code=%q，应为 intake_record_archived", code)
	}

	// 已撤销/已忽略同样不可改。
	if _, err := fx.led.UpdateCheckedParts(fx.track, intake.StatusReverted, "", nil); err != nil {
		t.Fatal(err)
	}
	if rec := postMove(t, map[string]any{"id": fx.track, "dst": filepath.Join(fx.root, "x.mp3")}); rec.Code != http.StatusConflict {
		t.Errorf("已撤销应 409，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_record_revoked" {
		t.Errorf("code=%q，应为 intake_record_revoked", code)
	}
}

func TestHandleIntakeMovePathGuards(t *testing.T) {
	// 没有目标音乐库目录：直接拒绝，不能拿音乐目录兜底。
	noRoot := moveEnv(t, false)
	if rec := postMove(t, map[string]any{"id": noRoot.track, "dst": filepath.Join(noRoot.root, "a.mp3")}); rec.Code != http.StatusBadRequest {
		t.Errorf("没有目标库应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_target_root_unset" {
		t.Errorf("code=%q，应为 intake_target_root_unset", code)
	}

	fx := moveEnv(t, true)
	outside := filepath.Join(t.TempDir(), "库外.mp3")
	if rec := postMove(t, map[string]any{"id": fx.track, "dst": outside}); rec.Code != http.StatusBadRequest {
		t.Errorf("库外路径应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_path_outside_root" {
		t.Errorf("code=%q，应为 intake_path_outside_root", code)
	}

	if rec := postMove(t, map[string]any{"id": fx.track, "dst": fx.dst}); rec.Code != http.StatusBadRequest {
		t.Errorf("同路径应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_path_unchanged" {
		t.Errorf("code=%q，应为 intake_path_unchanged", code)
	}

	if rec := postMove(t, map[string]any{"id": fx.track, "dst": filepath.Join(fx.root, "歌词.lrc")}); rec.Code != http.StatusBadRequest {
		t.Errorf("非音频后缀应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_path_not_audio" {
		t.Errorf("code=%q，应为 intake_path_not_audio", code)
	}

	if rec := postMove(t, map[string]any{"id": fx.track, "dst": filepath.Join(fx.root, "同名.flac")}); rec.Code != http.StatusBadRequest {
		t.Errorf("换扩展名应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_ext_mismatch" {
		t.Errorf("code=%q，应为 intake_ext_mismatch", code)
	}

	// 目标已存在：绝不覆盖。
	occupied := filepath.Join(fx.root, "已经在这.mp3")
	if err := os.WriteFile(occupied, []byte("别的歌"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := postMove(t, map[string]any{"id": fx.track, "dst": occupied}); rec.Code != http.StatusConflict {
		t.Errorf("目标已存在应 409，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_target_exists" {
		t.Errorf("code=%q，应为 intake_target_exists", code)
	}
	if b, err := os.ReadFile(occupied); err != nil || string(b) != "别的歌" {
		t.Fatalf("拒绝覆盖时目标内容不能变：%v %q", err, string(b))
	}

	// 源文件被用户手工挪走 / 删掉：账本还在也不能改。
	if err := os.Remove(fx.dst); err != nil {
		t.Fatal(err)
	}
	if rec := postMove(t, map[string]any{"id": fx.track, "dst": filepath.Join(fx.root, "新位置.mp3")}); rec.Code != http.StatusConflict {
		t.Errorf("源文件不存在应 409，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "intake_source_file_missing" {
		t.Errorf("code=%q，应为 intake_source_file_missing", code)
	}
}

// IntakeMaintenance 是后台定时入口：过期的已确认记录要归档，已落位但还没进
// 曲库的记录必须原地不动（否则「撤销」会找不到文件）。
func TestIntakeMaintenanceArchivesAndKeepsUnscanned(t *testing.T) {
	httpapiEnv(t)
	root := t.TempDir()
	old := filepath.Join(root, "老歌.mp3")
	fresh := filepath.Join(root, "新歌.mp3")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 账本直接落盘构造：一条「已人工确认且确认时间早于保留期」，
	// 一条刚入库还没进曲库。MarkReview 会把 review_at 写成现在，所以只能这样造。
	oldAt := time.Now().AddDate(0, 0, -(intake.ConfirmedRetentionDays + 5)).Unix()
	doc := map[string]any{"entries": []interface{}{
		map[string]any{"id": "old1", "at": oldAt, "source": "manual", "src": "x", "dst": old,
			"status": intake.StatusPlaced, "review": intake.ReviewOK, "review_at": oldAt, "job_id": "job1"},
		map[string]any{"id": "new1", "at": time.Now().Unix(), "source": "auto", "src": "y", "dst": fresh,
			"status": intake.StatusPlaced},
	}}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.DataDir(), "intake.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}

	app.New().Intake.Maintenance()

	if e, ok := led.FindByID("old1"); ok && e.Status != intake.StatusArchived {
		t.Fatalf("超过保留期的已确认记录应归档，实际 %q", e.Status)
	}
	// 新鲜记录还没进曲库：状态必须保持 placed，不能提前标成已入库。
	if e, ok := led.FindByID("new1"); !ok || e.Status != intake.StatusPlaced {
		t.Fatalf("未进曲库的记录不该改状态：%v %+v", ok, e)
	}

	// 空账本再跑一次：什么都不做也不能崩。
	httpapiEnv(t)
	app.New().Intake.Maintenance()
}

// 成功路径：音频搬到新位置、账本 dst 跟着改、备注里带上「路径已改」。
func TestHandleIntakeMoveSuccess(t *testing.T) {
	fx := moveEnv(t, true)
	newDst := filepath.Join(fx.root, "周杰伦", "叶惠美", "01 以父之名（重制）.mp3")

	rec := postMove(t, map[string]any{"id": fx.track, "dst": newDst})
	if rec.Code != http.StatusOK {
		t.Fatalf("改路径应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("应返回 JSON：%v", err)
	}
	if body["ok"] != true {
		t.Fatalf("应 ok=true：%v", body)
	}

	if _, err := os.Stat(newDst); err != nil {
		t.Fatalf("文件应已移到新位置：%v", err)
	}
	if _, err := os.Stat(fx.dst); !os.IsNotExist(err) {
		t.Fatalf("旧位置应已清空：%v", err)
	}

	e, ok := fx.led.FindByID(fx.track)
	if !ok {
		t.Fatal("账本记录不应消失")
	}
	if !strings.EqualFold(filepath.Clean(e.Dst), filepath.Clean(newDst)) {
		t.Fatalf("账本 dst 应改为新路径，实际 %q", e.Dst)
	}
	if !strings.Contains(e.Note, "路径已改") {
		t.Fatalf("备注应记下改路径：%q", e.Note)
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		t.Fatalf("改路径不该改状态，实际 %q", e.Status)
	}
}

// 文件落位后账本保存失败仍要返回错误，但曲库索引同步分支必须执行，
// 不能因账本失败把旧路径条目留在曲库里。
func TestHandleIntakeMoveLedgerFailureStillReturnsError(t *testing.T) {
	fx := moveEnv(t, true)
	newDst := filepath.Join(fx.root, "周杰伦", "叶惠美", "01 以父之名（账本失败）.mp3")
	blocker := filepath.Join(store.DataDir(), "intake.json")
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blocker, "held"), 0o755); err != nil {
		t.Fatal(err)
	}

	rec := postMove(t, map[string]any{"id": fx.track, "dst": newDst})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("账本保存失败应 500，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "intake_move_ledger_failed" {
		t.Fatalf("code=%q，应为 intake_move_ledger_failed", code)
	}
	if _, err := os.Stat(newDst); err != nil {
		t.Fatalf("文件应已落位到新路径：%v", err)
	}
	if _, err := os.Stat(fx.dst); !os.IsNotExist(err) {
		t.Fatalf("旧位置文件应已删除：%v", err)
	}
	if e, ok := fx.led.FindByID(fx.track); !ok || !strings.EqualFold(filepath.Clean(e.Dst), filepath.Clean(fx.dst)) {
		t.Fatalf("账本保存失败后应保持旧路径：ok=%v dst=%q", ok, e.Dst)
	}
}
