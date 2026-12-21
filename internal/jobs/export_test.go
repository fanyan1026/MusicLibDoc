package jobs

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// SetAutoScrapeState 记录状态与中文摘要（日志、老客户端和不支持结构化段的数据用）。
func SetAutoScrapeState(status, summary string) { setAutoScrapeState(status, summary) }
