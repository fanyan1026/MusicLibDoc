package store

// ConfigPatch 是设置页提交补丁的类型化视图：指针字段用来区分「本次没提交」
// 与「显式提交了空值/零值」，校验只依赖这里声明的字段，不再由 handler
// 自己拆 body 重复判断。
//
// Values 是现有白名单清洗器的结果，负责把补丁叠到已保存配置上；类型化字段
// 负责校验这类值语义（是否存在、范围、空列表与未提交的区别）。
import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type ConfigPatch struct {
	MusicDirs          *[]string
	AllowedSymlinkDirs *[]string
	ExcludeDirs        *[]string
	OrganizeRoot       *string
	OrganizeInbox      *string
	ListenPort         *int

	values Obj
}

// NewConfigPatch 解析请求体里的配置补丁。它只做语法和白名单清洗；依赖当前
// 配置的判断统一放到 Validate。
func NewConfigPatch(body Obj) *ConfigPatch {
	p := &ConfigPatch{values: SanitizeConfigPatch(body)}
	if v, ok := body["music_dirs"]; ok {
		dirs := core.ParseStringList(v)
		p.MusicDirs = &dirs
	}
	if v, ok := body["allowed_symlink_dirs"]; ok {
		dirs := core.ParseStringList(v)
		p.AllowedSymlinkDirs = &dirs
	}
	if v, ok := body["exclude_dirs"]; ok {
		dirs := core.ParseStringList(v)
		p.ExcludeDirs = &dirs
	}
	if raw, ok := p.values["organize"].(Obj); ok {
		if v, ok := raw["root"].(string); ok {
			root := filepath.Clean(v)
			p.OrganizeRoot = &root
		}
		if v, ok := raw["inbox"].(string); ok {
			inbox := filepath.Clean(v)
			p.OrganizeInbox = &inbox
		}
	}
	if v, ok := body["listen_port"]; ok {
		port := int(core.NumOr(v, 0))
		p.ListenPort = &port
	}
	return p
}

// Values 返回清洗后的补丁，供 MergeObj 合并落盘。
func (p *ConfigPatch) Values() Obj {
	if p == nil {
		return Obj{}
	}
	return p.values
}

// Empty 表示既没有可落盘字段，也没有提交监听端口。
func (p *ConfigPatch) Empty() bool {
	return p == nil || (len(p.values) == 0 && p.ListenPort == nil)
}

// Validate 是配置补丁的统一语义校验入口：目录更新规则与端口范围都在这里，
// current 是本次更新前的类型化快照。返回 nil 表示可以落盘。
func (p *ConfigPatch) Validate(current *Config) *ConfigValidationError {
	if p == nil {
		return nil
	}
	if p.ListenPort != nil && !core.ValidPort(*p.ListenPort) {
		return &ConfigValidationError{
			Code:    "port_range_invalid",
			Message: "端口范围 1-65535",
			Params:  model.NoteParams{"min": core.MinPort, "max": core.MaxPort},
		}
	}
	var currentDirs []string
	if current != nil {
		currentDirs = current.MusicDirs
	}
	if p.MusicDirs != nil {
		if err := ValidateMusicDirsUpdate(currentDirs, *p.MusicDirs); err != nil {
			return err
		}
	}
	if p.OrganizeRoot != nil {
		if err := validatePatchRootPath("organize.root", *p.OrganizeRoot); err != nil {
			return err
		}
	}
	if p.OrganizeInbox != nil {
		if err := validatePatchRootPath("organize.inbox", *p.OrganizeInbox); err != nil {
			return err
		}
	}
	if p.AllowedSymlinkDirs != nil {
		// 软链白名单的非法项由 SanitizeConfigPatch 按历史行为过滤；这里只保留
		// 字段存在性并拒绝危险根/已存在但不可用的目录，供调用方明确报错。
		for _, raw := range *p.AllowedSymlinkDirs {
			d := strings.TrimSpace(raw)
			if d != "" && !ValidConfiguredRoot(d) {
				return &ConfigValidationError{
					Code:    "allowed_symlink_dir_invalid",
					Message: "软链白名单目录路径不合法：" + d,
					Params:  model.NoteParams{"path": d},
				}
			}
		}
	}
	return nil
}

func validatePatchRootPath(field, p string) *ConfigValidationError {
	if issue := validateConfigRootPath(field, p); issue != nil {
		return &ConfigValidationError{
			Code:    "config_root_path_invalid",
			Message: "根目录必须是合法的绝对路径：" + p,
			Params:  model.NoteParams{"field": issue.Field, "path": issue.Path},
		}
	}
	return nil
}
