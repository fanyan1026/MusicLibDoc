package scan

// 歌词双语检查：把配对结果分成「可直接整理」和「只提示」两级问题。
// 与曲目巡检主体拆开，避免单文件过长；逻辑仍属同一个 inspectCtx。

import (
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// checkBilingual 检查中英混排与重复行。
func (c *inspectCtx) checkBilingual(parsed core.Parsed) {
	if len(parsed.Entries) == 0 {
		return
	}
	bp := core.BilingualProblems(parsed.Entries, core.BilingualGap)
	if c.biMode == "merge" {
		// 用户选择“合并”时，中英写在同一行就是目标形态，不再报未统一。
		var keep []pair
		for _, p := range bp {
			if p.Kind != "inline" {
				keep = append(keep, p)
			}
		}
		bp = keep
	}
	dups := core.DuplicateLines(parsed.Entries, core.DupTsTol)
	if len(bp) > 0 {
		c.pushBilingualParts(bp, len(dups))
	}
	if len(dups) > 0 {
		c.push("lyric_duplicated", "low",
			fmt.Sprintf("%d 处歌词重复（同一时间轴出现相同内容）", len(dups)),
			"merge_bilingual", map[string]any{"dups": len(dups)})
	}
}

// splitBilingual 按「有没有官方译文这个真值证据」把配对分成两堆：
// strong 可直接整理；weak 只提示。
// 判据统一成「只有平台确实给过译文才算强证据」：这时双行必然是原句+译文，可以放心
// 整理。来源未知与「确认没有译文」同档——两者都是「没有证据」，不能因为歌词是从
// 别处拷来的就换个标准；没有证据时中英分行更可能是原词本来就夹英文、或粉丝加的
// 注脚，按「双语未整理」提供一键整理会把原词改成「英文在上、中文在下」的译文格式。
func splitBilingual(bp []pair, transKnown, trans bool) (strong, weak []pair) {
	for _, p := range bp {
		if p.Kind == "inline" || !(transKnown && trans) {
			weak = append(weak, p)
			continue
		}
		strong = append(strong, p)
	}
	return strong, weak
}

// pushBilingualParts 按 inline/gap/order 三类分别计数，再分成两级问题：
// 强形态（中英各占一条时间轴、顺序不对）报 bilingual_unmerged，可直接整理；
// 弱形态（中英写在同一行）报 bilingual_suspect，只做提醒——同行混排分不清
// 「合并式译文」和「原句本来就中英混写」，不该和确定的双语混为一谈。
// 已知没有官方译文时，gap/order 也归到弱形态（见 splitBilingual）。
func (c *inspectCtx) pushBilingualParts(bp []pair, dups int) {
	strong, weak := splitBilingual(bp, c.transKnown, c.trans)
	gaps, orders := 0, 0
	for _, p := range strong {
		switch p.Kind {
		case "gap":
			gaps++
		case "order":
			orders++
		}
	}
	inlines, downgraded := 0, 0
	for _, p := range weak {
		if p.Kind == "inline" {
			inlines++
			continue
		}
		downgraded++
	}
	if gaps > 0 || orders > 0 {
		var bits []string
		if gaps > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中英两句各占一条时间轴", gaps))
		}
		if orders > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中文在上（应为英文在上）", orders))
		}
		c.push("bilingual_unmerged", "low",
			"平台有官方译文，但中英双语未统一："+strings.Join(bits, "；"),
			"merge_bilingual", map[string]any{"pairs": gaps + orders, "dups": dups})
	}
	if inlines > 0 || downgraded > 0 {
		var bits []string
		if inlines > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中英写在同一行", inlines))
		}
		if downgraded > 0 {
			// 没有真值证据时不替用户下结论：确认没有译文的与来源未知的，都只说
			// 「没有证据」，引导用户自己看，而不是让他以为这一定是原词。
			why := "未确认有官方译文"
			if c.transKnown && !c.trans {
				why = "没有官方译文"
			}
			bits = append(bits, fmt.Sprintf("%d 处中英分行但%s（多半是原词或注脚）", downgraded, why))
		}
		c.push("bilingual_suspect", "low", "疑似双语："+strings.Join(bits, "；"),
			"merge_bilingual", map[string]any{"pairs": inlines + downgraded, "dups": dups})
	}
}
