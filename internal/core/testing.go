package core

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的访问器在定义处直接导出，不要在这里做转发壳。

type ZhDict = zhDict

// PrefixSet 暴露词典前缀集合，供并发回归测试使用。
func (d *zhDict) PrefixSet(locale string) map[string]bool { return d.prefixSet(locale) }

// CombinedScore 供跨包回归测试使用：带源先验的 100 分刻度综合分。
// 生产路径在 core 内部直接用 CombinedFinalScore，不需要这个入口。
func CombinedScore(c Candidate, q Quality) float64 {
	return Round1(CombinedFinalScore(c.Score, q.Score, effectivePrior(c), 0))
}

// SourcePriority 供跨包集成测试使用（provider 注册后 core 确实查得到权重）。
// 生产路径在 core 内部直接用 sourcePrior，不需要这个导出壳。
func SourcePriority(label string) float64 { return sourcePrior(label) }
