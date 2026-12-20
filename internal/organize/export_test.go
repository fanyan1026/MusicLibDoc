package organize

import (
	"strings"
	"time"
)

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// RegionStamp 是给前端看的「识别于」时间。
func RegionStamp() int64 { return time.Now().Unix() }

// seedLookup 在清单里找一位艺人：名字整体匹配，或去掉括号补充说明后匹配
// （「Adele (阿黛尔)」这类标签写法也能命中）。
func seedLookup(name string) (RegionEntry, bool) {
	if name = strings.TrimSpace(name); name == "" {
		return RegionEntry{}, false
	}
	if e, ok := SeedArtists()[normArtistKey(name)]; ok {
		return e, true
	}
	// 去掉末尾括号里的中文注释 / 英文注释再试一次。
	if i := strings.IndexFunc(name, func(r rune) bool { return r == '(' || r == '（' }); i > 0 {
		base := name[:i]
		if e, ok := SeedArtists()[normArtistKey(base)]; ok {
			return e, true
		}
	}
	return RegionEntry{}, false
}
