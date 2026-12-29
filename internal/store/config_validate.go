package store

// 配置变更的唯一校验入口：HTTP 设置页与 CLI/脚本写配置都必须走这里，
// 不在 handler 里各自复制一套范围判断和错误文案。

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// ConfigValidationError 是配置补丁校验失败的结构化结果，由调用方翻译为
// HTTP 错误响应或命令退出提示，配置层不直接写 HTTP 状态码。
type ConfigValidationError struct {
	Code    string
	Message string
	Params  model.NoteParams
}

func (e *ConfigValidationError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// rootPathIssue 是配置根目录校验的统一结果：恢复、设置页补丁和启动校验都
// 走同一套「绝对路径 + 非卷根 + 可解析目录」规则，调用方只负责把 Kind
// 翻译成各自的错误码。
type rootPathIssue struct {
	Kind  string // unsafe / not_dir / unresolvable
	Field string
	Path  string
}

const (
	rootIssueUnsafe       = "unsafe"
	rootIssueNotDir       = "not_dir"
	rootIssueUnresolvable = "unresolvable"
)

// validateConfigRootPath 校验单个根目录值：拒绝非绝对路径、卷根/文件系统根
// 及无法解析的路径；暂时离线的目录保留字面值，等挂载恢复后再由运行期检查。
func validateConfigRootPath(field, raw string) *rootPathIssue {
	p := strings.TrimSpace(raw)
	if p == "" {
		return nil
	}
	if !filepath.IsAbs(p) {
		return &rootPathIssue{Kind: rootIssueUnsafe, Field: field, Path: raw}
	}
	st := ClassifyRoot(p)
	if st.Class != RootInvalid {
		return nil
	}
	switch st.Reason {
	case RootReasonNotDir:
		return &rootPathIssue{Kind: rootIssueNotDir, Field: field, Path: raw}
	case RootReasonUnresolvable:
		return &rootPathIssue{Kind: rootIssueUnresolvable, Field: field, Path: raw}
	default:
		return &rootPathIssue{Kind: rootIssueUnsafe, Field: field, Path: raw}
	}
}

// ValidateMusicDirsUpdate 校验设置页提交的 music_dirs 变更。
// 只校验新增/改动的目录：NAS 挂载或存储池临时离线时，已保存的目录允许保留，
// 否则用户连 SMTP / 企业微信通知设置都改不了；已有目录时不允许提交空列表，
// 避免前端配置读取失败后按空配置回填把音乐目录全部清掉。
func ValidateMusicDirsUpdate(current, next []string) *ConfigValidationError {
	if len(current) > 0 && len(next) == 0 {
		return &ConfigValidationError{
			Code:    "music_dirs_empty",
			Message: "音乐目录不能为空（当前已配置 " + strconv.Itoa(len(current)) + " 个目录）",
			Params:  model.NoteParams{"count": len(current)},
		}
	}
	oldDirs := make(map[string]bool, len(current))
	for _, p := range current {
		oldDirs[filepath.Clean(strings.TrimSpace(p))] = true
	}
	for _, p := range next {
		p = strings.TrimSpace(p)
		if oldDirs[filepath.Clean(p)] {
			continue
		}
		if !ValidMusicDir(p) {
			return &ConfigValidationError{
				Code:    "music_dir_invalid",
				Message: "音乐目录不存在或不是绝对路径：" + p,
				Params:  model.NoteParams{"path": p},
			}
		}
	}
	return nil
}
