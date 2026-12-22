package store

import (
	"testing"
)

// 地区类别表保存时必须整表替换：删行清码后，旧 map/dirs 不能靠 MergeObj 递归留下来。
func TestRegionCategoryTablesReplaceInsteadOfMerge(t *testing.T) {
	cfg := defaultConfig()
	org := cfg["organize"].(Obj)
	reg := org["regions"].(Obj)
	reg["map"] = Obj{"CN": "华语", "US": "欧美", "CUSTOM": "自建"}
	reg["dirs"] = Obj{"华语": "中文", "自建": "自建目录"}

	patch := SanitizeConfigPatch(Obj{"organize": Obj{"regions": Obj{
		"map":          Obj{"JP": "日韩"},
		"dirs":         Obj{"日韩": "日韩目录"},
		"map_explicit": true,
	}}})
	got := MergeObj(cfg, patch)
	gotReg := got["organize"].(Obj)["regions"].(Obj)

	mapNow := gotReg["map"].(Obj)
	if len(mapNow) != 1 || mapNow["JP"] != "日韩" {
		t.Fatalf("regions.map 应整表替换为只剩 JP，实际 %#v", mapNow)
	}
	if _, still := mapNow["CN"]; still {
		t.Fatalf("删掉的 CN 仍被合并保留：%#v", mapNow)
	}
	dirsNow := gotReg["dirs"].(Obj)
	if len(dirsNow) != 1 || dirsNow["日韩"] != "日韩目录" {
		t.Fatalf("regions.dirs 应整表替换，实际 %#v", dirsNow)
	}
	if gotReg["map_explicit"] != true {
		t.Fatalf("map_explicit 未保存：%#v", gotReg["map_explicit"])
	}
}

// 默认配置里有一整套内置码：磁盘上的 map/dirs 必须在读配置时整表覆盖，
// 否则保存时删掉的码会被默认值在下次 LoadConfig 时补回来。
func TestStoredRegionTablesReplaceDefaultsOnLoad(t *testing.T) {
	stored := Obj{"organize": Obj{"regions": Obj{
		"map":  Obj{"CN": "华语"},
		"dirs": Obj{"华语": "中文"},
	}}}
	markRegionTablesForReplace(stored)
	got := MergeObj(defaultConfig(), stored)
	gotReg := got["organize"].(Obj)["regions"].(Obj)

	mapNow := gotReg["map"].(Obj)
	if len(mapNow) != 1 || mapNow["CN"] != "华语" {
		t.Fatalf("磁盘上的 map 应整表覆盖默认内置码，实际 %#v", mapNow)
	}
	if _, still := mapNow["US"]; still {
		t.Fatalf("默认内置码 US 被错误合并回来：%#v", mapNow)
	}
	dirsNow := gotReg["dirs"].(Obj)
	if len(dirsNow) != 1 || dirsNow["华语"] != "中文" {
		t.Fatalf("磁盘上的 dirs 应整表覆盖默认值，实际 %#v", dirsNow)
	}
}

// 只改地区总开关时不能带出空的 map 补丁，否则会把已保存的国家码映射清空。
func TestRegionPatchWithoutMapKeepsSavedTable(t *testing.T) {
	cfg := defaultConfig()
	org := cfg["organize"].(Obj)
	reg := org["regions"].(Obj)
	reg["map"] = Obj{"CN": "华语", "US": "欧美"}
	reg["dirs"] = Obj{"华语": "中文"}

	patch := SanitizeConfigPatch(Obj{"organize": Obj{"regions": Obj{
		"enabled": false,
	}}})
	got := MergeObj(cfg, patch)
	gotReg := got["organize"].(Obj)["regions"].(Obj)
	if gotReg["enabled"] != false {
		t.Fatalf("enabled 未更新：%#v", gotReg["enabled"])
	}
	if mapNow := gotReg["map"].(Obj); mapNow["CN"] != "华语" || mapNow["US"] != "欧美" {
		t.Fatalf("没传 map 时不应清空旧映射：%#v", mapNow)
	}
	if dirsNow := gotReg["dirs"].(Obj); dirsNow["华语"] != "中文" {
		t.Fatalf("没传 dirs 时不应清空旧目录映射：%#v", dirsNow)
	}
}
