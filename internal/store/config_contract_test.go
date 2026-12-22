package store

// 配置出厂形状的 JSON 契约锁：后续把 map[string]any 配置改成类型化结构时，
// 序列化出来的键名、默认值、数组/对象形状必须与旧版完全一致。
// 有意修改默认值时设置 UPDATE_GOLDEN=1 重新生成并检查 diff。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultConfigJSONContract(t *testing.T) {
	got, err := json.MarshalIndent(defaultConfig(), "", "  ")
	if err != nil {
		t.Fatalf("序列化默认配置失败：%v", err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "config_defaults.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取配置快照失败（首次生成请设置 UPDATE_GOLDEN=1）：%v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("默认配置 JSON 形状发生变化，禁止悄悄改前端协议。\n实际：\n%s\n期望：\n%s", got, want)
	}
}
