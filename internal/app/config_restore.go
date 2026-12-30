package app

// 配置损坏恢复用例：校验损坏状态、恢复备份并补写操作审计。

import (
	"errors"
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ErrConfigNotCorrupt 表示当前配置并未处于损坏状态，不允许走恢复流程。
var ErrConfigNotCorrupt = errors.New("配置当前不处于损坏状态，无需恢复")

// RestoreCorruptConfig 恢复损坏配置；成功时补写一条敏感操作审计。
// source 为空时由 store 选择最近一份可用备份。
func (s *ConfigService) RestoreCorruptConfig(source, actor string) (string, error) {
	if !store.ConfigCorrupt() {
		return "", ErrConfigNotCorrupt
	}
	restored, err := store.RestoreConfigBackup(source)
	if err != nil {
		return "", err
	}
	// 这条路由绕过 RequireAuth，不经过统一写操作审计中间件；恢复配置属于
	// 敏感操作，成功时必须自己补一条，否则账本里看不到谁在什么时候恢复过。
	if err := store.AppendAudit("恢复损坏配置", "config_restore_corrupt", restored, actor, http.StatusOK, "source="+source); err != nil {
		store.Logf("WARN", "Failed to write the operation audit log: "+err.Error())
	}
	return restored, nil
}
