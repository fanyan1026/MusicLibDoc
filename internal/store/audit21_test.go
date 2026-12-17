package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 只带 regions.split 的补丁不能重置 enabled/default：
// 以前只要补丁里有 regions，就无条件写 enabled=true、default=""。
func TestRegionsPartialPatchKeepsOtherKeys(t *testing.T) {
	base := Obj{
		"organize": Obj{
			"regions": Obj{
				"enabled": false,
				"default": "未分类",
				"split":   Obj{"mode": "auto"},
			},
		},
	}
	patch := SanitizeConfigPatch(Obj{
		"organize": Obj{
			"regions": Obj{"split": Obj{"male": "男歌手"}},
		},
	})
	merged := MergeObj(base, patch)
	reg := merged["organize"].(Obj)["regions"].(Obj)
	if b, _ := reg["enabled"].(bool); b {
		t.Fatalf("enabled 不应被补丁重置为 true：%#v", reg)
	}
	if s := core.Str(reg["default"]); s != "未分类" {
		t.Fatalf("default 不应被清空，实际 %q", s)
	}
	sp, _ := reg["split"].(Obj)
	if core.Str(sp["male"]) != "男歌手" {
		t.Fatalf("split.male 未写入：%#v", sp)
	}
	if core.Str(sp["mode"]) != "auto" {
		t.Fatalf("split.mode 不应被覆盖：%#v", sp)
	}
}
