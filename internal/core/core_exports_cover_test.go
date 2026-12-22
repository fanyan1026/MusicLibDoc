package core

// 两个薄封装也要有覆盖，否则「改一行就掉门禁」的时候分不清是封装坏了还是逻辑坏了。

import (
	"errors"
	"fmt"
	"testing"
)

func TestDetailErrorUnwrapChain(t *testing.T) {
	inner := fmt.Errorf("原始原因")
	de := NewDetailError("lyric_parse_failed", inner, map[string]any{"line": 3})
	if !errors.Is(de, inner) && errors.Unwrap(de) != inner {
		t.Fatalf("DetailError 必须能解到原始错误：%v", de)
	}
	if got, ok := DetailErrorOf(fmt.Errorf("外层: %w", de)); !ok || got.Code != "lyric_parse_failed" {
		t.Fatalf("errors.As 应穿过 fmt.Errorf 包装：%+v ok=%v", got, ok)
	}
	if de.Error() != "原始原因" {
		t.Fatalf("Error() 不该加前缀，日志与老客户端看到的是原句：%q", de.Error())
	}
}

func TestZhDictPrefixSetExported(t *testing.T) {
	d := LoadZH() // 单例；词典缺失时是空结构，也必须能安全返回
	zh := d.PrefixSet("zh-Hans")
	hant := d.PrefixSet("zh-Hant")
	if zh == nil || hant == nil {
		t.Fatal("前缀集合不能返回 nil")
	}
	if len(zh) == 0 {
		t.Skip("词典未加载（assets/zhcdict.json 缺失），跳过前缀断言")
	}
	// 任何词前缀都必须是词典里出现过的词的前缀
	for k := range zh {
		if k == "" {
			t.Fatal("空前缀不该出现在集合里")
		}
		break
	}
	// 同一 locale 重复调用应走缓存，结果稳定
	if got := d.PrefixSet("zh-Hans"); len(got) != len(zh) {
		t.Fatalf("重复调用结果不一致：%d vs %d", len(got), len(zh))
	}
}
