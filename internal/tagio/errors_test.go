package tagio

import (
	"errors"
	"fmt"
	"testing"
)

func TestKindOfSurvivesWrapping(t *testing.T) {
	base := &Error{Kind: KindUnsupportedField, Op: "write", Format: ".dff", Field: "album", Message: "不支持"}
	wrapped := fmt.Errorf("批量任务: %w", base)
	if got := KindOf(wrapped); got != KindUnsupportedField {
		t.Fatalf("包装后分类丢失：%q", got)
	}
	e := AsError(wrapped)
	if e == nil || e.Format != ".dff" || e.Field != "album" {
		t.Fatalf("包装后上下文丢失：%+v", e)
	}
	if !errors.Is(wrapped, base) {
		t.Fatal("errors.Is 应能命中契约错误")
	}
}

func TestKindOfPlainErrorIsEmpty(t *testing.T) {
	if got := KindOf(errors.New("permission denied")); got != "" {
		t.Fatalf("普通错误不应被误分类：%q", got)
	}
}
