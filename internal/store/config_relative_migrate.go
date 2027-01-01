package store

// 旧版配置允许在 music_dirs / allowed_symlink_dirs / organize.root / organize.inbox
// 里写相对路径；旧实现用 filepath.Abs 按进程工作目录解析。现在根目录必须是绝对路径，
// 直接拒绝会让老配置里的相对路径静默失效，因此在首次加载时做一次性迁移：
// 仅在「配置目录」或「当前启动目录」中恰好一处存在对应有效目录时才改写为绝对路径；
// 零处或多处都不猜，保留原值并报错让用户手动改。迁移前先备份旧配置，再原子保存。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
)

const legacyRelativeBackupMarker = ".pre-relative-migrate-"

// migrateLegacyRelativeConfig 在读取到有效旧配置后调用。返回更新后的配置对象与
// 字节内容；stale=true 表示加锁后发现磁盘配置已被另一个写者替换，调用方应重读。
// 迁移失败（候选不唯一/不存在、备份或保存失败）时不改磁盘也不改 stored，返回错误。
func migrateLegacyRelativeConfig(cfgLocked bool, path string, raw []byte, stored Obj) (Obj, []byte, bool, error) {
	if !cfgLocked {
		cfgMu.Lock()
		defer cfgMu.Unlock()
	}
	cur, rerr := os.ReadFile(path) // #nosec G304 -- 固定配置文件路径
	if rerr != nil || !bytes.Equal(cur, raw) {
		return stored, raw, true, nil
	}
	fields := legacyRelativeConfigFields(stored)
	if len(fields) == 0 {
		return stored, raw, false, nil
	}
	bases := legacyRelativeConfigBases(path)
	resolved := make(map[string]string, len(fields))
	var problems []string
	for _, field := range fields {
		if _, done := resolved[field.value]; done {
			continue
		}
		abs, err := resolveLegacyRelativeConfigPath(field.value, bases)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		resolved[field.value] = abs
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return stored, raw, false, fmt.Errorf("%s", strings.Join(problems, "；"))
	}
	migrated := cloneCfg(stored)
	rewriteLegacyRelativeConfigFields(migrated, resolved)
	newRaw, merr := json.MarshalIndent(migrated, "", "  ")
	if merr != nil {
		return stored, raw, false, fmt.Errorf("序列化迁移后的配置失败：%w", merr)
	}
	backup := legacyRelativeMigrationBackupName(path)
	if berr := AtomicWriteMode(backup, string(raw), 0o600); berr != nil {
		return stored, raw, false, fmt.Errorf("备份旧配置失败：%w", berr)
	}
	if _, cerr := commitConfigPair(path, newRaw, newRaw); cerr != nil {
		return stored, raw, false, fmt.Errorf("保存迁移后的配置失败：%w", cerr)
	}
	details := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, field := range fields {
		if seen[field.value] {
			continue
		}
		seen[field.value] = true
		details = append(details, field.value+" -> "+resolved[field.value])
	}
	Logf("INFO", "Migrated legacy relative config paths to absolute paths ("+strings.Join(details, "; ")+"); backup: "+backup)
	return migrated, newRaw, false, nil
}

type legacyRelativeField struct {
	field string
	value string
}

func legacyRelativeConfigFields(stored Obj) []legacyRelativeField {
	var out []legacyRelativeField
	addStrings := func(field string, v interface{}) {
		switch list := v.(type) {
		case []interface{}:
			for _, item := range list {
				if s, ok := item.(string); ok && isLegacyRelativeConfigPath(s) {
					out = append(out, legacyRelativeField{field: field, value: strings.TrimSpace(s)})
				}
			}
		case []string:
			for _, s := range list {
				if isLegacyRelativeConfigPath(s) {
					out = append(out, legacyRelativeField{field: field, value: strings.TrimSpace(s)})
				}
			}
		}
	}
	for _, field := range []string{"music_dirs", "allowed_symlink_dirs"} {
		addStrings(field, stored[field])
	}
	if org, ok := stored["organize"].(Obj); ok {
		for _, field := range []string{"root", "inbox"} {
			if s, ok := org[field].(string); ok && isLegacyRelativeConfigPath(s) {
				out = append(out, legacyRelativeField{field: "organize." + field, value: strings.TrimSpace(s)})
			}
		}
	}
	return out
}

func isLegacyRelativeConfigPath(raw string) bool {
	s := strings.TrimSpace(raw)
	return s != "" && !filepath.IsAbs(s)
}

func rewriteLegacyRelativeConfigFields(stored Obj, resolved map[string]string) {
	rewriteList := func(field string) {
		switch list := stored[field].(type) {
		case []interface{}:
			for i, item := range list {
				if s, ok := item.(string); ok {
					if abs, found := resolved[strings.TrimSpace(s)]; found {
						list[i] = abs
					}
				}
			}
		case []string:
			for i, s := range list {
				if abs, found := resolved[strings.TrimSpace(s)]; found {
					list[i] = abs
				}
			}
		}
	}
	rewriteList("music_dirs")
	rewriteList("allowed_symlink_dirs")
	if org, ok := stored["organize"].(Obj); ok {
		for _, field := range []string{"root", "inbox"} {
			if s, ok := org[field].(string); ok {
				if abs, found := resolved[strings.TrimSpace(s)]; found {
					org[field] = abs
				}
			}
		}
	}
}

// legacyRelativeConfigBases 返回旧相对路径可能相对的基准目录：配置文件所在目录
// （数据目录）与当前启动工作目录。两者相同则去重，避免把同一位置算成两个候选。
func legacyRelativeConfigBases(configPath string) []string {
	var bases []string
	add := func(p string) {
		if strings.TrimSpace(p) == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = filepath.Clean(p)
		}
		abs = filepath.Clean(abs)
		for _, existing := range bases {
			if sameConfigPath(existing, abs) {
				return
			}
		}
		bases = append(bases, abs)
	}
	add(filepath.Dir(configPath))
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	return bases
}

func sameConfigPath(a, b string) bool {
	if a == b {
		return true
	}
	if pathguard.CaseInsensitive(a) || pathguard.CaseInsensitive(b) {
		return strings.EqualFold(a, b)
	}
	return false
}

// resolveLegacyRelativeConfigPath 只接受「存在且是合法目录」的候选；软链指向根、
// 普通文件、不可解析路径都不算有效，避免迁移把危险路径固化成绝对路径。
func resolveLegacyRelativeConfigPath(rel string, bases []string) (string, error) {
	var candidates []string
	for _, base := range bases {
		cand := filepath.Clean(filepath.Join(base, rel))
		if !filepath.IsAbs(cand) {
			continue
		}
		if ClassifyRoot(cand).Class != RootReady {
			continue
		}
		dup := false
		for _, existing := range candidates {
			if sameConfigPath(existing, cand) {
				dup = true
				break
			}
		}
		if !dup {
			candidates = append(candidates, cand)
		}
	}
	switch len(candidates) {
	case 1:
		return candidates[0], nil
	case 0:
		return "", fmt.Errorf("配置里的相对路径 %q 在配置目录 %q 和当前启动目录 %q 下都不存在有效目录，请手动改为绝对路径",
			rel, safeBase(bases, 0), safeBase(bases, 1))
	default:
		sort.Strings(candidates)
		return "", fmt.Errorf("配置里的相对路径 %q 在多个候选位置都存在（%s），无法确定原意，请手动改为绝对路径",
			rel, strings.Join(candidates, "、"))
	}
}

func safeBase(bases []string, idx int) string {
	if idx < len(bases) {
		return bases[idx]
	}
	return "（不可用）"
}

func legacyRelativeMigrationBackupName(path string) string {
	base := fmt.Sprintf("%s%s%d", path, legacyRelativeBackupMarker, time.Now().UnixNano())
	name := base
	for i := 1; i < 100; i++ {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}
