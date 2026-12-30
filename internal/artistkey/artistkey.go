// Package artistkey 提供艺人名分组的纯归一化规则，供扫描、匹配与平台适配共用，
// 避免各层通过装配回调互相注入同一份字符串算法。
package artistkey

import (
	"regexp"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

var groupKeyRe = regexp.MustCompile(`[^\p{L}0-9]+`)

// GroupKey 去掉大小写、空格与标点，只保留字母和数字。
func GroupKey(s string) string {
	return groupKeyRe.ReplaceAllString(strings.ToLower(s), "")
}

// Key 先做繁转简再按分组规则归一，保证「張學友」和「张学友」落到同一个 key。
// 再统一常见乐队后缀和英文冠词：「黑豹 / 黑豹乐队」「Beyond / The Beyond」
// 会落到同一个 key。中英文名、艺名这种字面完全无关的写法没有可靠规律，
// 只能靠 config.json 里的 artist_aliases 手工合并。
func Key(s string) string {
	s = strings.TrimSpace(s)
	k := GroupKey(core.ToSimplified(s))
	for {
		changed := false
		if strings.HasPrefix(k, "the") && len([]rune(k)) > 3 {
			k = strings.TrimPrefix(k, "the")
			changed = true
		}
		for _, suffix := range []string{"乐队组合", "乐团组合", "合唱团", "乐队", "乐团", "组合", "band", "group", "orchestra"} {
			// 去掉后缀后至少留两个字符：否则「信乐团」会归一成「信」，
			// 与苏见信的艺名「信」撞车，乐团和主唱再也分不开。
			if strings.HasSuffix(k, suffix) && len([]rune(k)) > len([]rune(suffix))+1 {
				k = strings.TrimSuffix(k, suffix)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return k
}
