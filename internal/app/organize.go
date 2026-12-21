package app

// 整理域的命令/规则：配置合并、路径边界、入库命中判断与执行结果格式化。
// HTTP 仍负责预览/批量请求的解析和 ACL，文件规划与执行在 internal/organize。

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func OrganizeCfg(body core.Obj) core.Obj {
	cfg := store.LoadConfig()
	if len(body) == 0 {
		return cfg
	}
	raw, ok := body["organize"].(core.Obj)
	if !ok || len(raw) == 0 {
		return cfg
	}
	patch := store.SanitizeConfigPatch(core.Obj{"organize": raw})
	po, ok := patch["organize"].(core.Obj)
	if !ok || len(po) == 0 {
		return cfg
	}
	base := core.Obj{}
	if cur, ok := cfg["organize"].(core.Obj); ok {
		for k, v := range cur {
			base[k] = v
		}
	}
	cfg["organize"] = store.MergeObj(base, po)
	return cfg
}

func IntakeTagTarget(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return false
	}
	led, err := intake.Default()
	if err != nil {
		return false
	}
	for _, e := range led.List(0, "", "") {
		if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
			continue
		}
		if strings.EqualFold(filepath.Clean(e.Dst), clean) {
			return true
		}
	}
	return false
}
