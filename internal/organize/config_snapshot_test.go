package organize

import (
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestConfigFromSnapshotMatchesConfigFrom(t *testing.T) {
	cases := []struct {
		name string
		raw  store.Obj
	}{
		{"empty", store.Obj{}},
		{"empty organize section", store.Obj{"organize": store.Obj{}}},
		{"defaults with partial organize", store.Obj{"organize": store.Obj{"inbox": " /in ", "root": " /lib "}}},
		{"full regions and categories", store.Obj{
			"organize": store.Obj{
				"inbox": " /in ", "root": " /lib ", "template": " {分类}/{艺人} ", "overwrite": " ALWAYS ",
				"delete_source": true, "auto_ingest": true, "auto_ingest_delay": float64(10),
				"verify_integrity": true, "reuse_album_dir": false,
				"ffmpeg_path": " /ff ", "ffprobe_path": " /fp ",
				"categories": []interface{}{
					store.Obj{"dir": " 华语 ", "keywords": []interface{}{" mandopop ", "", "国语"}, "script": " HAN "},
					store.Obj{"dir": "", "keywords": []interface{}{"ignored"}},
				},
				"regions": store.Obj{
					"enabled": true,
					"skip":    []interface{}{" CN ", "", "US"},
					"dirs":    store.Obj{"其它": "其他", "华语": "国语", "": "x"},
					"manual":  store.Obj{"Artist Name": "国语", "群星": "其他"},
					"map":     store.Obj{"cn": "国语", "bad": "群星"},
					"default": "群星",
					"split":   store.Obj{"mode": "ON", "male": " 男 ", "female": "", "group": "组合"},
				},
			},
		}},
		{"legacy split and clamped delay", store.Obj{
			"organize": store.Obj{
				"auto_ingest_delay": float64(9999), "verify_integrity": false,
				"regions": store.Obj{
					"enabled": false,
					"split":   store.Obj{"enabled": true, "male": "男声"},
				},
			},
		}},
		{"legacy split off", store.Obj{
			"organize": store.Obj{
				"auto_ingest_delay": float64(-5),
				"regions":           store.Obj{"split": store.Obj{"enabled": false}},
			},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := configFromMap(tc.raw)
			got := ConfigFromSnapshot(store.ConfigFromObj(tc.raw))
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("snapshot mismatch:\nwant: %#v\ngot:  %#v", want, got)
			}
		})
	}
	if got := ConfigFromSnapshot(nil); !reflect.DeepEqual(got, configFromMap(map[string]any{})) {
		t.Fatalf("nil snapshot mismatch: %#v", got)
	}
}
