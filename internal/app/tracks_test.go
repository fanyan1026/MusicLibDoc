package app

// 标记写入的边界：不支持的标记一律拒绝（不碰曲库），回显文案与码保持老约定。

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/fix"
)

func TestFlagTracksRejectsUnknownFlag(t *testing.T) {
	s := New()
	if _, err := s.Tracks.FlagTracks([]string{"t1"}, "bogus", true, false); !errors.Is(err, ErrUnsupportedFlag) {
		t.Fatalf("未知标记应返回 ErrUnsupportedFlag：%v", err)
	}
}

func TestFlagBatchMessage(t *testing.T) {
	cases := []struct {
		flag string
		want string
		code string
	}{
		{"perfect", "标记已处理", "flag_batch_perfect"},
		{"instrumental", "标记纯音乐", "flag_batch_instrumental"},
		{"notbilingual", "标记非双语", "flag_batch_notbilingual"},
		{"clear", "取消标记", "flag_batch_clear"},
	}
	for _, c := range cases {
		msg, code := flagBatchMessage(c.flag, 3, 0)
		if code != c.code {
			t.Fatalf("%s 的 code 是 %q，想要 %q", c.flag, code, c.code)
		}
		if msg != c.want+" 3 首" {
			t.Fatalf("%s 的文案是 %q，想要 %q", c.flag, msg, c.want+" 3 首")
		}
	}
	msg, _ := flagBatchMessage("perfect", 2, 1)
	if msg != "标记已处理 2 首，跳过 1 首" {
		t.Fatalf("跳过数没拼进文案：%q", msg)
	}
}

// 标记边界 JSON 协议：批量回显参数与错误参数保持旧字段名。
func TestFlagBoundaryJSONContract(t *testing.T) {
	if raw, err := json.Marshal(FlagBatchParams{N: 2, Skipped: 1}); err != nil || string(raw) != `{"n":2,"skipped":1}` {
		t.Fatalf("批量标记参数 JSON 不符：%s %v", raw, err)
	}
	if raw, err := json.Marshal(fix.FlagParams{Name: "bogus"}); err != nil || string(raw) != `{"name":"bogus"}` {
		t.Fatalf("单曲标记参数 JSON 不符：%s %v", raw, err)
	}
	if raw, err := json.Marshal(fix.FlagParams{}); err != nil || string(raw) != `{}` {
		t.Fatalf("空标记参数应编码为空对象：%s %v", raw, err)
	}
}
