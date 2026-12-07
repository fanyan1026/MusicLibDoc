package core

// 手工维护：本文件只保留必须导出的别名与真实现，勿由迁移脚本覆盖。
// 类型实现（如 zhDict）仍为小写，对外用导出别名暴露；函数多为真实现而非包装。

// ZhDict 让 main 包的旧测试仍能通过别名访问词典类型（小写类型 + 导出别名）。
type ZhDict = zhDict

var (
	BilingualGap    = bilingualGap
	DupTsTol        = dupTsTol
	MetaTagRe       = metaTagRe
	PlaceholderTiRe = placeholderTiRe
)

// PrefixSet 暴露词典前缀集合，供并发回归测试使用。
func (d *zhDict) PrefixSet(locale string) map[string]bool { return d.prefixSet(locale) }
