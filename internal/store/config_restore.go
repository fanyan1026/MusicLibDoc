package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// corruptBackupName 生成纳秒级唯一留档名，并在极端情况下（时钟精度不足或
// 同名文件已存在）追加序号，避免同一秒内连续两次损坏时改名互相覆盖/失败。
func corruptBackupName(path string) string {
	base := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
	name := base
	for i := 1; i < 100; i++ {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}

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

// validateRestoredConfigPaths 拒绝恢复源里明显的越界根配置：手工修复的
// .corrupt 或旧 lastgood 可能带着 "/"、卷根、相对路径（如 ".."）或指向根的
// 软链，若原样写回会让 music_dirs / allowed_symlink_dirs 边界失效。
// 其余字段保持历史兼容不清洗。
func validateRestoredConfigPaths(parsed Obj) error {
	for _, field := range []string{"music_dirs", "allowed_symlink_dirs"} {
		v, ok := parsed[field]
		if !ok {
			continue
		}
		for _, p := range core.ParseStringList(v) {
			issue := validateConfigRootPath(field, p)
			if issue == nil {
				continue
			}
			switch issue.Kind {
			case rootIssueNotDir:
				return restorePathError("config_restore_path_not_dir",
					"恢复源路径不是目录（"+field+"）："+p, field, p)
			case rootIssueUnresolvable:
				return restorePathError("config_restore_path_unresolvable",
					"恢复源路径无法解析，请检查权限、挂载状态或软链是否成环（"+field+"）："+p, field, p)
			default:
				return restorePathError("config_restore_unsafe_path",
					"恢复源包含非法根目录（"+field+"）："+p, field, p)
			}
		}
	}
	return nil
}

func restorePathError(code, msg, field, p string) error {
	return core.NewAppError(code, msg, model.NoteParams{"field": field, "path": p})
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
	if err := validateRestoredConfigPaths(parsed); err != nil {
		return "", err
	}
	// 根目录已有更精确的错误分类；其余字段（端口、整理目录、软链白名单）
	// 复用设置页同一套 ValidateConfigPatch 校验。目录存在性以恢复源自身为准：
	// 备份里的离线/未挂载音乐目录不应被当成「新增目录」拒绝。
	cur := &Config{MusicDirs: core.ParseStringList(parsed["music_dirs"])}
	if verr := ValidateConfigPatch(parsed, cur); verr != nil {
		return "", core.NewAppError(verr.Code, "恢复源配置校验失败："+verr.Message, verr.Params)
	}
	snapshotOK, err := commitConfigPair(cfgPath(), b, b)
	if err != nil {
		return "", core.NewAppError("config_restore_write_failed", "写回配置失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	// 恢复同样走事务对：从手工修复的 .corrupt 恢复时刷新 .lastgood，
	// 避免下一次恢复又退回更早的旧快照；失败时事务文件留待下次读盘重放。
	configSnapshotted.Store(snapshotOK)
	resetConfigCacheWithAllowed(core.ParseStringList(parsed["allowed_symlink_dirs"]))
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	clearConfigReadFailed()
	Logf("INFO", "Config restored from backup: "+src)
	return src, nil
}
