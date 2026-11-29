package main

import (
	"encoding/json"
	"testing"
)

// 回归：JSON 反序列化出的嵌套对象必须能断言为 Obj，否则设置保存、
// 通知测试、重启后曲库加载、SMTP 密码隐藏全部会静默失效。
func TestJSONNestedObjectIsObj(t *testing.T) {
	var raw Obj
	if err := json.Unmarshal([]byte(`{"notify":{"email_enabled":true},"tracks":{"a":{"id":"a"}}}`), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["notify"].(Obj); !ok {
		t.Fatalf("nested notify type = %T, want Obj", raw["notify"])
	}
	if _, ok := raw["tracks"].(Obj); !ok {
		t.Fatalf("nested tracks type = %T, want Obj", raw["tracks"])
	}
}
