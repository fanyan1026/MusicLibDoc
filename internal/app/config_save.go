package app

// 配置保存用例：校验补丁、宽根告警、端口临时文件预检与原子提交。
// HTTP 只保留鉴权、运行时端口展示（重启提示）与响应字段拼装。

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trackissue"
)

// portConfigMu 串行化「端口临时文件预检 → 保存配置 → 端口原子提交」整段，
// 避免两个管理员/两个标签页并发保存时，后一个请求的端口值覆盖前一个的临时文件、
// 或互相 rename 导致端口值与已落盘配置不一致。
var portConfigMu sync.Mutex

type ConfigSaveCommand struct {
	Body map[string]any
}

type ConfigSaveOutcome struct {
	Saved         store.Obj
	PortChanged   bool
	PortVal       int
	PortCommitted bool
	Warnings      []string
}

type ConfigSaveFailure struct {
	Status  int
	Code    string
	Message string
	Params  model.NoteParams
}

// SaveConfig 校验并保存设置补丁；端口有变更时先预检可写性、配置落盘后再提交端口。
func (s *ConfigService) SaveConfig(cmd ConfigSaveCommand) (ConfigSaveOutcome, *ConfigSaveFailure) {
	body := cmd.Body
	if verr := store.ValidateConfigPatch(body, store.LoadConfigSnapshot()); verr != nil {
		return ConfigSaveOutcome{}, &ConfigSaveFailure{Status: 400, Code: verr.Code, Message: verr.Message, Params: verr.Params}
	}
	portChanged, portVal := false, 0
	if v, ok := body["listen_port"]; ok {
		portChanged = true
		portVal = int(core.NumOr(v, 0))
	}
	patch := store.SanitizeConfigPatch(body)
	if len(patch) == 0 && !portChanged {
		return ConfigSaveOutcome{}, &ConfigSaveFailure{Status: 400, Code: "config_nothing_to_save", Message: "没有可保存的设置"}
	}
	// 保存前只需记下旧根集合用于「新增宽根」告警，窄读快照即可，
	// 不必为两条列表深拷贝整份配置。
	oldRoots := store.Obj{}
	if snap := store.LoadConfigSnapshot(); snap != nil {
		oldRoots["music_dirs"] = snap.MusicDirs
		oldRoots["allowed_symlink_dirs"] = snap.AllowedSymlinkDirs
	}
	savedCfg, portCommitted, warns, fail := saveConfigPatch(patch, portChanged, portVal)
	if fail != nil {
		return ConfigSaveOutcome{}, fail
	}
	warns = append(warns, newBroadMusicDirWarnings(body, oldRoots)...)
	return ConfigSaveOutcome{Saved: savedCfg, PortChanged: portChanged, PortVal: portVal,
		PortCommitted: portCommitted, Warnings: warns}, nil
}

// WritePortValue 立即把端口值写入数据目录（首设等场景复用）：
// 先写唯一临时文件预检，再原子 rename 成正式 port 文件。
func (s *ConfigService) WritePortValue(port int) error {
	portConfigMu.Lock()
	defer portConfigMu.Unlock()
	tmp, err := configStagePort(port)
	if err != nil {
		return err
	}
	return configCommitPort(tmp)
}

// saveConfigPatch 保存配置补丁；端口有变更时，先在唯一临时文件预检可写性、配置落盘
// 成功后再原子提交端口。整段在 portConfigMu 内串行，并发保存不会共用/覆盖临时文件，
// 也不会出现端口值与已落盘配置不一致。失败返回结构化错误。
// portCommitted 表示端口临时文件是否已成功 rename 提交，供上层决定是否追加重启提示。
func saveConfigPatch(patch map[string]any, portChanged bool, portVal int) (saved store.Obj, portCommitted bool, warns []string, fail *ConfigSaveFailure) {
	if !portChanged {
		saved, warns, fail = configApplyPatch(patch)
		return saved, false, warns, fail
	}
	portConfigMu.Lock()
	defer portConfigMu.Unlock()
	tmp, err := configStagePort(portVal)
	if err != nil {
		return nil, false, nil, &ConfigSaveFailure{Status: 500, Code: "port_write_failed", Message: "端口写入失败：" + err.Error(), Params: model.NoteParams{"detail": err.Error()}}
	}
	saved, warns, fail = configApplyPatch(patch)
	if fail != nil {
		_ = os.Remove(tmp)
		return nil, false, nil, fail
	}
	if err := configCommitPort(tmp); err != nil {
		warns = append(warns, "端口文件未能更新，请重启后检查监听端口")
		return saved, false, warns, nil
	}
	return saved, true, warns, nil
}

// configStagePort 在 DataDir() 下用 CreateTemp 生成唯一临时文件写入端口值，预检
// 目录可写/有权限。临时文件名带随机后缀，并发保存不会互相覆盖；写失败清理临时文件
// 并返回 error，配置此时尚未落盘，不会留下半截状态。
func configStagePort(port int) (string, error) {
	f, err := os.CreateTemp(store.DataDir(), "port-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.WriteString(core.Str(port)); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	// 配置已落盘后端口文件才提交；先 fsync 临时文件，避免掉电留下空/半截 port 文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// syncDataDirQuiet 对数据目录做一次尽力而为的 fsync，让 port 文件 rename 与
// 普通文件系统崩溃恢复语义对齐；部分文件系统不支持目录 fsync，失败不阻塞保存。
func syncDataDirQuiet() {
	if d, err := os.Open(store.DataDir()); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// configCommitPort 配置保存成功后，把唯一临时端口文件原子 rename 成正式 port 文件。
// 只返回 error、不在内部写 HTTP 响应：由 handler 统一决定响应（200+warnings），
// 避免「先 500 后 200」的双响应。提交失败清掉临时文件；正式端口文件未被覆盖，旧值仍在。
func configCommitPort(tmp string) error {
	portFile := filepath.Join(store.DataDir(), "port")
	if err := atomicfs.RenameRetry(tmp, portFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDataDirQuiet()
	return nil
}

// configApplyPatch 在锁内合并补丁并保存；返回非致命告警或结构化错误。
// 前端设置页每次都会带上 artist_aliases，即使一个字没改；必须在锁内
// 比较新旧值，否则每保存一次 SMTP / 标签设置都会白重建整套曲库视图。
func configApplyPatch(patch map[string]any) (store.Obj, []string, *ConfigSaveFailure) {
	aliasesChanged := false
	saved, warns, err := store.UpdateConfigWithResult(func(cfg map[string]any) error {
		if v, ok := patch["artist_aliases"]; ok {
			aliasesChanged = !sameStringList(v, cfg["artist_aliases"])
		}
		if v, ok := patch["music_dirs"]; ok && !sameStringList(v, cfg["music_dirs"]) {
			store.MarkMusicDirsUserSet(cfg)
		}
		store.MergeObj(cfg, patch)
		return nil
	})
	if err != nil {
		return nil, nil, &ConfigSaveFailure{Status: 500, Code: "config_save_failed", Message: "保存失败", Params: model.NoteParams(core.DetailParams(err))}
	}
	trackissue.InvalidateRenameCache()
	// artist_aliases 存在 config.json 里、不经过曲库版本号；真的改了才让
	// 聚合视图缓存失效，否则歌手合并结果最长 5 分钟都不会刷新。
	if aliasesChanged {
		store.LibraryCache().Reset()
	}
	return saved, warns, nil
}

// sameStringList 比较两份字符串列表是否包含同样的行（顺序无关）。
// 用于判断设置页送来的 artist_aliases 是否真的变化，避免无谓地重置曲库视图缓存。
func sameStringList(a, b interface{}) bool {
	count := map[string]int{}
	for _, s := range core.ParseStringList(a) {
		s = strings.TrimSpace(s)
		if s != "" {
			count[s]++
		}
	}
	for _, s := range core.ParseStringList(b) {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		count[s]--
		if count[s] < 0 {
			return false
		}
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// broadPoolRootTarget 返回路径对应的 fnOS 整池挂载根：支持字面 /volN，
// 也支持软链别名解析到 /volN；解析函数可在测试中替换以覆盖跨平台场景。
func broadPoolRootTarget(p string, resolve func(string) (string, error)) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", false
	}
	if store.IsFnOSPoolRoot(p) {
		return path.Clean(p), true
	}
	if (!filepath.IsAbs(p) && !strings.HasPrefix(p, "/")) || resolve == nil {
		return "", false
	}
	real, err := resolve(filepath.Clean(p))
	if err != nil {
		return "", false
	}
	target := path.Clean(filepath.ToSlash(real))
	if !store.IsFnOSPoolRoot(target) {
		return "", false
	}
	return target, true
}

type broadMusicWarning struct {
	key  string
	text string
}

// broadMusicDirWarningItems 覆盖 music_dirs 与 allowed_symlink_dirs，按字段+路径去重。
func broadMusicDirWarningItems(body map[string]any) []broadMusicWarning {
	var out []broadMusicWarning
	for _, f := range []struct{ field, label string }{
		{"music_dirs", "音乐目录"},
		{"allowed_symlink_dirs", "软链白名单目录"},
	} {
		v, ok := body[f.field]
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, raw := range core.ParseStringList(v) {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			target, broad := broadPoolRootTarget(p, pathguard.ResolveSymlinks)
			if !broad {
				continue
			}
			key := f.field + "\x00" + filepath.Clean(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			if f.field == "music_dirs" {
				if target == path.Clean(p) {
					out = append(out, broadMusicWarning{key: key,
						text: "音乐目录 " + p + " 是 fnOS 存储池挂载根，扫描/整理可能覆盖整个存储池；建议改填其中的音乐子目录"})
				} else {
					out = append(out, broadMusicWarning{key: key,
						text: "音乐目录 " + p + " 指向 fnOS 存储池挂载根 " + target + "，扫描/整理可能覆盖整个存储池；建议改填其中的音乐子目录"})
				}
				continue
			}
			if target == path.Clean(p) {
				out = append(out, broadMusicWarning{key: key,
					text: "软链白名单目录 " + p + " 是 fnOS 存储池挂载根，可能放行整个存储池；建议改填其中的音乐子目录"})
			} else {
				out = append(out, broadMusicWarning{key: key,
					text: "软链白名单目录 " + p + " 指向 fnOS 存储池挂载根 " + target + "，可能放行整个存储池；建议改填其中的音乐子目录"})
			}
		}
	}
	return out
}

// BroadMusicDirWarnings 对 fnOS 整池挂载根（/volN，及指向它的软链别名）给出
// 非阻塞告警：普通挂载点仍允许作为音乐根，但整池根覆盖入库/改名/删源可能
// 触及池内其它应用数据。自动授权路径已在 AuthorizedPaths 拒绝池根。
func (s *ConfigService) BroadMusicDirWarnings(body map[string]any) []string {
	items := broadMusicDirWarningItems(body)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.text)
	}
	return out
}

// newBroadMusicDirWarnings 只提示相对当前配置新增的宽根，避免未改动的历史
// /volN 在每次保存无关设置时重复告警。
func newBroadMusicDirWarnings(body map[string]any, current store.Obj) []string {
	items := broadMusicDirWarningItems(body)
	if len(items) == 0 {
		return nil
	}
	old := map[string]bool{}
	for _, field := range []string{"music_dirs", "allowed_symlink_dirs"} {
		for _, raw := range core.ParseStringList(current[field]) {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			old[field+"\x00"+filepath.Clean(p)] = true
		}
	}
	var out []string
	for _, it := range items {
		if !old[it.key] {
			out = append(out, it.text)
		}
	}
	return out
}
