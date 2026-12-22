// Package core 承载与 IO、网络、全局状态无关的歌词/匹配纯算法。
// 这里不读取配置、不访问曲库、不发起网络请求；外部依赖通过参数或
// EnsureLyric 注入，因此可以被独立测试和复用。
package core

// Candidate 描述一个歌词候选。
type Candidate struct {
	Source   string
	ID       string
	Title    string
	Artist   string
	Album    string
	Duration float64
	Text     string
	HasSync  bool
	Score    float64
	// Trans 表示这份正文里已经合入了平台官方译文（网易云 tlyric / QQ trans）。
	// 它是「这首确实是双语歌词」的真值证据，比按字形猜语种可靠得多。
	Trans bool
}

// EnsureLyric 由 provider 层注入：候选缺少正文时按来源拉取一次。
// core 本身不依赖任何网络实现。
var EnsureLyric func(cfg map[string]any, c *Candidate) string

// Pair 是双语歌词配对结果，供 main 包的既有代码按原名使用。
type Pair = pair
