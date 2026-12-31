package model

import (
	"reflect"
	"testing"
)

// 新字段忘了归类时直接失败，避免 RecheckTrack / 扫描合并各自维护字段清单再漂移。
func TestTrackExportedFieldsAllClassified(t *testing.T) {
	typ := reflect.TypeOf(Track{})
	classes := TrackFieldClasses()
	seen := map[string]bool{}
	var missing []string
	var walk func(reflect.Type)
	walk = func(rt reflect.Type) {
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if f.Anonymous {
				walk(f.Type)
				continue
			}
			if !f.IsExported() {
				continue
			}
			seen[f.Name] = true
			if _, ok := classes[f.Name]; !ok {
				missing = append(missing, f.Name)
			}
		}
	}
	walk(typ)
	if len(missing) > 0 {
		t.Fatalf("model.Track 有导出字段未归类到 TrackFieldClass：%v", missing)
	}
	for name := range classes {
		if !seen[name] {
			t.Errorf("TrackFieldClasses 含不存在的字段：%s", name)
		}
	}
	if len(classes) != len(seen) {
		t.Fatalf("字段分类数 %d 与 Track 导出字段数 %d 不一致", len(classes), len(seen))
	}
}
