package jobs

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

func jsonRoundTripForAutoBaselineTest(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigrateAutoBaselinesEquivalentOnly(t *testing.T) {
	oldSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000)},
		[]interface{}{int64(14), int64(1700000000), "md5"},
		tracksig.RulesVer, "std",
	}
	newSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		tracksig.RulesVer, "std",
	}
	oldDB := jsonRoundTripForAutoBaselineTest(t, oldSig)
	newDB := jsonRoundTripForAutoBaselineTest(t, newSig)
	newKey := tracksig.SigKey(newSig)
	oldText := fmt.Sprint(oldSig)

	rec := codec.TrackFromObj(map[string]any{"auto_sig": oldText, "auto_try_sig": tracksig.SigKey(oldSig)})
	if !migrateAutoBaselines(&rec, oldDB, newSig) {
		t.Fatal("旧秒级签名等价时基线应迁移")
	}
	if rec.AutoSig != newKey || rec.AutoTrySig != newKey {
		t.Fatalf("基线未改写为当前规范键：%v", rec)
	}

	// 已经升级到纳秒 sig 的库：旧基线还是秒级文本，也必须迁移。
	rec2 := codec.TrackFromObj(map[string]any{"auto_sig": oldText, "auto_try_sig": tracksig.SigText(oldSig)})
	if !migrateAutoBaselines(&rec2, newDB, newSig) {
		t.Fatal("已升级库里的旧秒级基线文本也应迁移")
	}
	if rec2.AutoSig != newKey || rec2.AutoTrySig != newKey {
		t.Fatalf("已升级库基线未改写：%v", rec2)
	}

	// 文件真的变了：不能把旧版本基线改写成新签名，否则变更会被跳过。
	changed := []interface{}{
		[]interface{}{int64(6), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		tracksig.RulesVer, "std",
	}
	rec3 := codec.TrackFromObj(map[string]any{"auto_sig": oldText})
	if migrateAutoBaselines(&rec3, oldDB, changed) {
		t.Fatal("文件大小变化时不能迁移旧基线")
	}
	if rec3.AutoSig != oldText {
		t.Fatalf("文件变化时应保留旧基线：%v", rec3.AutoSig)
	}

	// 已经是当前新签名的旧文本渲染（只是数字格式不同）应规范化为 JSON 键。
	rec4 := codec.TrackFromObj(map[string]any{"auto_sig": fmt.Sprint(changed)})
	if !migrateAutoBaselines(&rec4, oldDB, changed) || rec4.AutoSig != tracksig.SigKey(changed) {
		t.Fatalf("当前签名的旧文本渲染应规范化：%v", rec4.AutoSig)
	}
}
