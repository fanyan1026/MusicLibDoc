package scan

// 「平台明确没有官方译文」这条真值证据如何影响双语判定：
// 未知来源照旧按形态判；已知没有译文时，中英分行降级成只提示，避免一键整理
// 把原词（或粉丝注脚）改成「英文在上、中文在下」的译文格式。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestSplitBilingualDowngradesWithoutOfficialTranslation(t *testing.T) {
	bp := []pair{{Kind: "gap"}, {Kind: "order"}, {Kind: "inline"}}

	// 判据统一：只有「平台确实给过译文」才算强证据，来源未知与确认没有译文同档。
	strong, weak := splitBilingual(bp, false, false)
	if len(strong) != 0 || len(weak) != 3 {
		t.Fatalf("来源未知时全部只能提示：strong=%d weak=%d", len(strong), len(weak))
	}

	strong, weak = splitBilingual(bp, true, false)
	if len(strong) != 0 || len(weak) != 3 {
		t.Fatalf("平台确认没有译文时全部只能提示：strong=%d weak=%d", len(strong), len(weak))
	}

	strong, weak = splitBilingual(bp, true, true)
	if len(strong) != 2 || len(weak) != 1 {
		t.Fatalf("有官方译文时分行形态可整理、同行混排仍只提示：strong=%d weak=%d", len(strong), len(weak))
	}
}

func issueCodes(c *inspectCtx) map[string]int {
	out := map[string]int{}
	for _, it := range c.issues {
		out[it.Code]++
	}
	return out
}

func TestPushBilingualPartsUsesSourceHint(t *testing.T) {
	// 平台明确没有译文：分行形态只能提示，不能落成「双语未整理」。
	c := &inspectCtx{rec: model.Track{}, transKnown: true}
	c.pushBilingualParts([]pair{{Kind: "gap"}, {Kind: "order"}}, 0)
	codes := issueCodes(c)
	if codes["bilingual_unmerged"] != 0 {
		t.Fatalf("没有官方译文时不该报双语未整理：%+v", c.issues)
	}
	if codes["bilingual_suspect"] != 1 {
		t.Fatalf("应报一条疑似双语：%+v", c.issues)
	}

	// 有官方译文：仍按强形态处理。
	c2 := &inspectCtx{rec: model.Track{}, transKnown: true, trans: true}
	c2.pushBilingualParts([]pair{{Kind: "gap"}}, 0)
	codes = issueCodes(c2)
	if codes["bilingual_unmerged"] != 1 || codes["bilingual_suspect"] != 0 {
		t.Fatalf("有官方译文时该报未整理：%+v", c2.issues)
	}

	// 来源未知：与「确认没有译文」同档，同样只提示。
	c3 := &inspectCtx{rec: model.Track{}}
	c3.pushBilingualParts([]pair{{Kind: "gap"}, {Kind: "inline"}}, 0)
	codes = issueCodes(c3)
	if codes["bilingual_unmerged"] != 0 || codes["bilingual_suspect"] != 1 {
		t.Fatalf("来源未知时只能报疑似双语：%+v", c3.issues)
	}
}

// 来源标记必须沿记录带进带出：全库扫描的三方合并会删掉「旧记录有、新记录没有」的字段。
func TestTransHintRoundTripsThroughInspect(t *testing.T) {
	for _, want := range []bool{true, false} {
		rec := InspectTrackWithHint("/music/a/b/none.flac", "", Config{}, InspectHint{LrcTransKnown: true, LrcTrans: want})
		if !rec.HasLrcTrans() || rec.LrcTrans != want {
			t.Fatalf("lrc_trans 应原样写回记录：want=%v got known=%v val=%v", want, rec.HasLrcTrans(), rec.LrcTrans)
		}
	}
	// 没有提示时不写这个字段，避免把「未知」伪装成「明确没有译文」。
	rec := InspectTrackWithHint("/music/a/b/none.flac", "", Config{}, InspectHint{})
	if rec.HasLrcTrans() {
		t.Fatalf("没有来源提示时不该写 lrc_trans：%v", rec.LrcTrans)
	}
}

// 来源标记只对「当时那份正文」有效：用户手改或第三方工具覆盖 .lrc 之后，
// 歌词签名会变化，旧标记必须失效，否则双语整理会把原词当译文改坏。
func TestTransHintDropsWhenLyricsChanged(t *testing.T) {
	lrc := []interface{}{128, int64(1700000000), "md5-a"}
	old := codec.TrackFromObj(map[string]any{
		"lrc_trans": true,
		"sig":       []interface{}{[]interface{}{1, 2, "audio"}, lrc, RulesVer, "auto"},
	})
	if got := transHintOf(old, true, lrc); !got.LrcTransKnown || !got.LrcTrans {
		t.Fatalf("歌词未变时应沿用标记：%+v", got)
	}
	// 正文被替换：md5 变化说明不再是同一份歌词。
	changed := []interface{}{128, int64(1700000100), "md5-b"}
	if got := transHintOf(old, true, changed); got.LrcTransKnown {
		t.Fatalf("歌词已变更时不能沿用标记：%+v", got)
	}
	// 只是 touch 或改了 mtime：正文没变，证据仍然有效。
	touched := []interface{}{128, int64(1700009999), "md5-a"}
	if got := transHintOf(old, true, touched); !got.LrcTransKnown {
		t.Fatalf("只改 mtime 时不应丢掉标记：%+v", got)
	}
	// 歌词文件被删掉：签名变成空，同样失效。
	if got := transHintOf(old, true, []interface{}{0, 0, ""}); got.LrcTransKnown {
		t.Fatalf("歌词文件消失后不能沿用标记：%+v", got)
	}
}

func TestTransHintWithoutComparableSignature(t *testing.T) {
	// 早期库的 sig 可能没有歌词签名，无法判断正文是否变化，保守沿用。
	old := codec.TrackFromObj(map[string]any{"lrc_trans": false, "sig": []interface{}{[]interface{}{1, 2, "audio"}, "legacy"}})
	if got := transHintOf(old, true, []interface{}{0, 0, ""}); !got.LrcTransKnown || got.LrcTrans {
		t.Fatal("签名不可判定时应沿用旧标记")
	}
	if got := transHintOf(model.Track{}, false, []interface{}{0, 0, ""}); got.LrcTransKnown {
		t.Fatal("没有旧记录时不应给出提示")
	}
	if got := transHintOf(codec.TrackFromObj(map[string]any{"sig": []interface{}{}}), true, []interface{}{0, 0, ""}); got.LrcTransKnown {
		t.Fatal("旧记录没有 lrc_trans 时不应给出提示")
	}
}
