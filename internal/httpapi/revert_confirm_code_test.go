package httpapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

// 账本缺大小与修改时间（旧记录）时，撤销接口应返回可本地化的 409 revert_needs_confirm，
// 而不是 500，也不能把文件搬走。
func TestIntakeRevertNeedsConfirmForUnknownFingerprint(t *testing.T) {
	env := setupIntakeEnv(t, false)
	dst := filepath.Join(env.root, "专辑", "歌.mp3")
	writeMP3Fixture(t, dst)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(intake.Entry{
		Source: intake.SourceManual, Src: filepath.Join(env.inbox, "歌.mp3"), Dst: dst,
		Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := postJSON(t, "/api/intake/revert", `{"id":`+jsonStr(e.ID)+`}`)
	if rec.Code != 409 || decodeErrCode(t, rec) != "revert_needs_confirm" {
		t.Fatalf("应 409 revert_needs_confirm，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("被拒时库内文件不应移动：%v", err)
	}
}
