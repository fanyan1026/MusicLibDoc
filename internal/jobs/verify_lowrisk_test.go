package jobs

import (
	"errors"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestVerifyLocalPrecheckReadErrorIsUnknown(t *testing.T) {
	out, ok := verifyLocalPrecheck(model.Track{ID: "t1", Name: "song"}, map[string]any{}, "", errors.New("permission denied"))
	if !ok || out.Status != "unknown" || !strings.Contains(out.Detail, "读取本地歌词失败") {
		t.Fatalf("读取本地歌词失败应为 unknown 并保留原因，得到 ok=%v %#v", ok, out)
	}
	if strings.Contains(out.Detail, "不足 3 句") {
		t.Fatalf("读盘失败不能被当成歌词为空：%s", out.Detail)
	}
}
