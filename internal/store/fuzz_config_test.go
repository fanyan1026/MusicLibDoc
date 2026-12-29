package store

import (
	"encoding/json"
	"testing"
)

func FuzzDecodeConfigTxn(f *testing.F) {
	f.Add([]byte(`{"version":1,"generation":1,"config":"{}","config_sha256":"x","lastgood":"{}","lastgood_sha256":"y"}`))
	f.Add([]byte(`{"version":2}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		_, _ = decodeConfigTxn(raw)
	})
}

func FuzzSanitizeConfigPatch(f *testing.F) {
	f.Add([]byte(`{"music_dirs":["/music"],"allowed_symlink_dirs":["/allow"],"organize":{"root":"/music","inbox":"/inbox"}}`))
	f.Add([]byte(`{"cover_cache_max_mb":-1,"watch":{"enabled":true,"debounce_sec":0}}`))
	f.Add([]byte(`{"regions":{"map":{},"dirs":[]}}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		var body Obj
		if err := json.Unmarshal(raw, &body); err != nil {
			return
		}
		_ = SanitizeConfigPatch(body)
	})
}
