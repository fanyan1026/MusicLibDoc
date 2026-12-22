package core

import (
	"fmt"
	"testing"
)

func TestAppErrorCarriesCodeAndParams(t *testing.T) {
	err := NewAppError("example_failed", "示例失败：x", map[string]any{"detail": "x"})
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
	err := NewDetailError("lrc_write_io", base, map[string]any{"path": "x.lrc"})
	if err.Error() != "permission denied" {
		t.Fatalf("DetailError 不应改写原始消息，得到 %q", err.Error())
	}
	wrapped := fmt.Errorf("外层：%w", err)
	got, ok := DetailErrorOf(wrapped)
	if !ok || got.Code != "lrc_write_io" || got.Params["path"] != "x.lrc" {
		t.Fatalf("errors.As 应穿透 %%w 包装，得到 %#v ok=%v", got, ok)
	}
}

func TestEnsureDetailCodeAddsFallbackWithoutMutatingInput(t *testing.T) {
	params := map[string]any{"detail": "磁盘已满", "n": 1}
	got := EnsureDetailCode(params)
	if got["detail_code"] != InternalDetailCode || got["n"] != 1 {
		t.Fatalf("自动补码结果不对：%#v", got)
	}
	if _, ok := params["detail_code"]; ok {
		t.Fatalf("不应原地修改调用方参数：%#v", params)
	}

	explicit := map[string]any{"detail": "permission denied", "detail_code": "lrc_write_io"}
	if got := EnsureDetailCode(explicit); got["detail_code"] != "lrc_write_io" {
		t.Fatalf("已有明细码不应被覆盖：%#v", got)
	}
}

func TestDetailParamsPreserveWrapperAndDetailError(t *testing.T) {
	base := fmt.Errorf("permission denied")
	err := fmt.Errorf("已自动还原：%w", NewDetailError("lrc_write_io", base, map[string]any{
		"path": "x.lrc", "detail": "permission denied",
	}))
	got := DetailParams(err)
	if got["detail"] != "已自动还原：permission denied" || got["detail_reason"] != "permission denied" {
		t.Fatalf("外层/内层文本丢失：%#v", got)
	}
	if got["detail_code"] != "lrc_write_io" || got["path"] != "x.lrc" {
		t.Fatalf("DetailError 结构丢失：%#v", got)
	}

	params := map[string]any{"name": "Song"}
	with := WithDetail(params, fmt.Errorf("磁盘已满"))
	if with["name"] != "Song" || with["detail_code"] != InternalDetailCode {
		t.Fatalf("WithDetail 结果不对：%#v", with)
	}
	if len(params) != 1 {
		t.Fatalf("WithDetail 不应修改原参数：%#v", params)
	}
}
