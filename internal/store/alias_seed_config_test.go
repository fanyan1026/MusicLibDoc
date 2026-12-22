package store

// 歌手分组的内置别名开关必须能落盘：显式关闭后不能被默认 true 盖回去。

import (
	"testing"
)

func TestSanitizeKeepsArtistAliasSeedSwitch(t *testing.T) {
	out := SanitizeConfigPatch(Obj{"artist_alias_seed": false})
	v, ok := out["artist_alias_seed"].(bool)
	if !ok {
		t.Fatal("artist_alias_seed 未进入规范化配置，保存后会被丢弃")
	}
	if v {
		t.Fatal("关闭状态被改成了 true")
	}
}
