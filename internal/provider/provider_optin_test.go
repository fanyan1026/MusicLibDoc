package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProviderOnOptInMissingKeysDisabled(t *testing.T) {
	legacy := runtimeFromObj(map[string]any{"providers": map[string]any{"netease": true}})
	if ProviderOn(legacy, "kuwo") || ProviderOn(legacy, "kugou") {
		t.Fatal("老配置缺少酷我/酷狗键时应默认关闭")
	}
	if !ProviderOn(legacy, "netease") || !ProviderOn(legacy, "qq") {
		t.Fatal("老平台缺键仍默认开启")
	}
	if !ProviderOn(runtimeFromObj(map[string]any{}), "lrclib") || ProviderOn(runtimeFromObj(map[string]any{}), "kuwo") {
		t.Fatal("没有 providers 对象时新平台也应关闭、老平台保持开启")
	}
	explicit := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true, "kugou": false}})
	if !ProviderOn(explicit, "kuwo") || ProviderOn(explicit, "kugou") {
		t.Fatal("显式开关应覆盖默认值")
	}
	keys := OptInKeys()
	if len(keys) != 2 || keys[0] != "kuwo" || keys[1] != "kugou" {
		t.Fatalf("OptInKeys 应包含 kuwo/kugou：%v", keys)
	}
}

func TestEnsureLyricExSkipsDisabledProvider(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"status":200,"data":{"lrclist":[]}}`))
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)

	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": false}})
	c := &Candidate{Source: LabelKuwo, ID: "MUSIC_1"}
	text, err := EnsureLyricEx(cfg, c)
	if err != nil || text != "" || hits != 0 {
		t.Fatalf("关闭平台后不应发请求：text=%q err=%v hits=%d", text, err, hits)
	}
}
