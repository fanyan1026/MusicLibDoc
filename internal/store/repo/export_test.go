package repo

// RepoMode 返回当前激活的存储实现名（json / sqlite），供仓储单测确认模式切换。
func RepoMode() string {
	repoMu.Lock()
	defer repoMu.Unlock()
	if currentRepo == nil {
		return ""
	}
	return currentRepo.Name()
}
