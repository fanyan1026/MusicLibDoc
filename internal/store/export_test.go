package store

import ()

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// AudioExt 返回受支持音频扩展名集合的副本，调用方改动不会影响包内共享状态。
func AudioExt() map[string]bool {
	cp := make(map[string]bool, len(audioExt))
	for ext, ok := range audioExt {
		cp[ext] = ok
	}
	return cp
}

// DirProbeResultsCapped 返回深拷贝，并把每个根的 Failed 截断到 limit 条，
// 同时保留真实总数（FailedTotal）和截断标记。整库只读时失败目录可能有几千个，
// 全量塞进 /api/dirprobe 的 JSON 会明显变慢；完整清单由下载接口单独提供。
// limit<=0 表示不截断。
func DirProbeResultsCapped(limit int) []DirProbe {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return capDirProbeResultsLocked(limit)
}

// SameMusicDirs 比较两个配置的 music_dirs 是否一致（忽略顺序、空项与首尾空格）。
func SameMusicDirs(a, b Obj) bool {
	return sameDirSet(MusicDirs(a), MusicDirs(b))
}

// RepoMode 返回当前存储模式（json / sqlite），供状态接口和日志展示。
func RepoMode() string {
	repoMu.Lock()
	defer repoMu.Unlock()
	if currentRepo == nil {
		return ""
	}
	return currentRepo.Name()
}
