package core

import (
	"fmt"
	"testing"
)

func TestAppErrorCarriesCodeAndParams(t *testing.T) {
	err := NewAppError("example_failed", "示例失败：x", Obj{"detail": "x"})
	if _, ok := AppErrorOf(err); !ok {
		t.Fatal("AppErrorOf 应识别直接返回的领域错误")
	}
	if err.Error() != "示例失败：x" {
		t.Fatalf("Error() 应保留中文兜底，得到 %q", err.Error())
	}
	if err.Code != "example_failed" || err.Params["detail"] != "x" {
		t.Fatalf("code/params 丢失：%#v", err)
	}
}

func TestAppErrorSurvivesWrapping(t *testing.T) {
	base := NewAppError("wrapped_failed", "底层失败", nil)
	wrapped := fmt.Errorf("上层补充：%w", base)
	got, ok := AppErrorOf(wrapped)
	if !ok || got.Code != "wrapped_failed" {
		t.Fatalf("errors.As 应穿透 %%w 包装，得到 %#v ok=%v", got, ok)
	}
}

func TestDetailErrorKeepsMessageAndSurvivesWrapping(t *testing.T) {
	base := fmt.Errorf("permission denied")
	err := NewDetailError("lrc_write_io", base, Obj{"path": "x.lrc"})
	if err.Error() != "permission denied" {
		t.Fatalf("DetailError 不应改写原始消息，得到 %q", err.Error())
	}
	wrapped := fmt.Errorf("外层：%w", err)
	got, ok := DetailErrorOf(wrapped)
	if !ok || got.Code != "lrc_write_io" || got.Params["path"] != "x.lrc" {
		t.Fatalf("errors.As 应穿透 %%w 包装，得到 %#v ok=%v", got, ok)
	}
}
