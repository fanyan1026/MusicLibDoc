package jobs

import "github.com/fanyan1026/MusicLibDoc/internal/store"

// 以下 helper 只服务于单测：用原始 map 构造类型化配置快照后调用生产入口，
// 避免生产代码为了单测保留绕过类型检查的 map 兼容函数。

func normalizeWatchRoots(cfg map[string]any, dirs []string) []string {
	return normalizeWatchRootsWithConfig(store.ConfigFromObj(cfg), cfg, dirs)
}

func excludeSig(cfg map[string]any) string {
	return excludeSigSnapshot(store.ConfigFromObj(cfg))
}

func allowedSymlinkSig(cfg map[string]any) string {
	return allowedSymlinkSigSnapshot(store.ConfigFromObj(cfg))
}

func isWatchablePath(path string, cfg map[string]any) (string, bool) {
	snap := store.ConfigFromObj(cfg)
	return isWatchablePathWithPolicy(path, snap.RootPolicyForRoots(snap.MusicRoots()))
}
