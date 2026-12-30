package app

// 通知测试用例：允许用当前表单里的值直接测试而不必先保存；
// 凭据留空仍沿用已保存的值（sanitizeConfigPatch 不会把空的只写字段放进 patch）。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type NotifyTestCommand struct {
	Channel string
	Notify  map[string]any
}

func (s *ConfigService) SendNotifyTest(cmd NotifyTestCommand) notify.TestResult {
	snap := store.LoadConfigSnapshot()
	if len(cmd.Notify) > 0 {
		patch := store.SanitizeConfigPatch(map[string]any{"notify": cmd.Notify})
		if po, ok := patch["notify"].(map[string]any); ok && len(po) > 0 {
			snap = snap.WithNotifyOverride(po)
		}
	}
	return notify.SendNotifyTest(notify.ConfigFromSnapshot(snap), core.Str(cmd.Channel))
}
