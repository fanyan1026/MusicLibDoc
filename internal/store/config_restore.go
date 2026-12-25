package store

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// configRestoreSourceUsable 判断恢复源是否可用：必须是普通非空文件，且内容
// 是至少含一个字段的 JSON 对象。目录、损坏 JSON、null 和 {} 都不算可用。
func configRestoreSourceUsable(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path 只可能是固定的 lastgood 或已登记的 .corrupt 路径
	if err != nil {
		return false
	}
	var parsed Obj
	return json.Unmarshal(b, &parsed) == nil && len(parsed) > 0
}

// ConfigRestoreCandidate 返回默认恢复来源：优先最后一份有效快照，其次损坏备份。
// 损坏备份本身通常不是有效 JSON，需要用户手工修复后才能作为恢复源。
func ConfigRestoreCandidate() string {
	lastGood := cfgPath() + ".lastgood"
	if configRestoreSourceUsable(lastGood) {
		return lastGood
	}
	if p := ConfigCorruptBackup(); p != "" {
		return p
	}
	return ""
}

// RestoreConfigBackup 从 lastgood 或 .corrupt 备份恢复配置。恢复源必须是
// 有效 JSON，且只允许这两个固定位置，避免把任意文件读成配置。
func RestoreConfigBackup(source string) (string, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	lastGood := cfgPath() + ".lastgood"
	corrupt := ConfigCorruptBackup()
	var src string
	switch source {
	case "", "lastgood":
		src = lastGood
		if corrupt != "" && !configRestoreSourceUsable(src) {
			// 默认恢复源（lastgood）缺失、为空、非普通文件或 JSON 损坏时，
			// 回落到可能已由用户手工修复的 .corrupt 备份。
			src = corrupt
		} else if st, err := os.Stat(src); err != nil || st.Size() == 0 {
			return "", core.NewAppError("config_backup_missing", "没有可用的配置备份", nil)
		}
	case "corrupt":
		src = corrupt
		if src == "" {
			return "", core.NewAppError("config_corrupt_backup_missing", "没有配置损坏备份", nil)
		}
	default:
		return "", core.NewAppError("config_restore_source_unknown", "未知的恢复来源："+source, model.NoteParams{"source": source})
	}

	b, err := os.ReadFile(src) // #nosec G304 -- src 只可能是 config.json.lastgood 或受控的 .corrupt 路径
	if err != nil {
		return "", core.NewAppError("config_restore_read_failed", "读取恢复源失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	var parsed Obj
	if err := json.Unmarshal(b, &parsed); err != nil {
		return "", core.NewAppError("config_restore_invalid_json", "恢复源不是有效 JSON（"+filepath.Base(src)+"），请先手工修复后再恢复", model.NoteParams{"file": filepath.Base(src)})
	}
	if len(parsed) == 0 {
		return "", core.NewAppError("config_restore_empty", "恢复源是空配置，已拒绝覆盖", nil)
	}
	if err := AtomicWriteMode(cfgPath(), string(b), 0o600); err != nil {
		return "", core.NewAppError("config_restore_write_failed", "写回配置失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	if src != lastGood {
		// 从手工修复的 .corrupt 恢复时同步刷新 .lastgood，避免下一次恢复
		// 又退回更早的旧快照。失败时保持 configSnapshotted=false，让下次有效读取补写。
		if snapErr := writeConfigSnapshot(cfgPath(), b); snapErr != nil {
			Logf("WARN", "Failed to refresh the valid config snapshot after restore: "+snapErr.Error())
			configSnapshotted.Store(false)
		} else {
			configSnapshotted.Store(true)
		}
	} else {
		configSnapshotted.Store(true)
	}
	resetConfigCache()
	setAllowedSymlinkTargets(core.ParseStringList(parsed["allowed_symlink_dirs"]))
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	clearConfigReadFailed()
	Logf("INFO", "Config restored from backup: "+src)
	return src, nil
}
