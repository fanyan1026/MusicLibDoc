package app

// 单曲标记入口 FlagTrack：拒绝原因、预检不落盘、真跑真落盘。
// 与批量入口共用 fix.SetFlag，但这里多一层「记录不存在 / 未支持标记」的拒绝，
// 以及带读取基线的落盘，所以单独钉住。

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
)

func writeSingleTrackFixture(t *testing.T, id string, withLrc bool) map[string]any {
	t.Helper()
	dir := t.TempDir()
	audio := filepath.Join(dir, id+".mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{"id": id, "name": "歌", "path": audio}
	if withLrc {
		lrc := filepath.Join(dir, id+".lrc")
		if err := os.WriteFile(lrc, []byte("[00:01.00]一句\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rec["lrc_path"] = lrc
	}
	useTempConfig(t, map[string]any{"music_dirs": []interface{}{dir}})
	if err := appSaveTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	return rec
}

func TestFlagTrackRejectsUnknownTrackAndFlag(t *testing.T) {
	writeSingleTrackFixture(t, "t-once", true)
	s := New()

	// 记录不存在：错误要能和普通业务拒绝区分开（err 非 nil）。
	if _, _, _, _, ok, err := s.FlagTrack("t-missing", "perfect", true, false); ok || !errors.Is(err, ErrTrackNotFound) {
		t.Fatalf("不存在的曲目应返回 ErrTrackNotFound，实际 ok=%v err=%v", ok, err)
	}

	// 未知标记：不落盘，返回 flag_unknown，并把标记名放进结构化参数。
	if _, code, _, params, ok, err := s.FlagTrack("t-once", "bogus", true, false); ok || err != nil || code != "flag_unknown" {
		t.Fatalf("未知标记应被拒绝，实际 ok=%v code=%q err=%v", ok, code, err)
	} else if params.Name != "bogus" || params.Empty() {
		t.Fatalf("未知标记参数应带 name=bogus，实际 %+v", params)
	}
}

func TestFlagTrackRejectsFlagsNeedingLyrics(t *testing.T) {
	// 没有歌词文件时，「非双语」「已处理」都不能标记：它们的语义是
	// 「这份歌词我看过了」，没有歌词就没有可看的东西。
	rec := writeSingleTrackFixture(t, "t-nolrc", false)
	s := New()

	for _, flag := range []string{"notbilingual", "perfect"} {
		if _, code, _, _, ok, err := s.FlagTrack(core.Str(rec["id"]), flag, true, false); ok || err != nil || code != "flag_lyrics_missing" {
			t.Fatalf("%s 无歌词应被拒绝，实际 ok=%v code=%q err=%v", flag, ok, code, err)
		}
	}
	if manual := fix.ManualOf(appTrackObj("t-nolrc")); manual["notbilingual"] == true || manual["perfect"] == true {
		t.Fatalf("被拒绝的标记不该落进曲库：%v", manual)
	}
}

func TestFlagTrackDryRunKeepsDiskClean(t *testing.T) {
	writeSingleTrackFixture(t, "t-dry", true)
	s := New()

	if _, _, _, _, ok, err := s.FlagTrack("t-dry", "notbilingual", true, true); !ok || err != nil {
		t.Fatalf("预检应成功，实际 ok=%v err=%v", ok, err)
	}
	if manual := fix.ManualOf(appTrackObj("t-dry")); manual["notbilingual"] == true {
		t.Fatalf("预检不该落盘：%v", manual)
	}

	// 真跑：这次必须落到磁盘，重新从库里读出来的记录能看到标记与指纹。
	if _, _, _, _, ok, err := s.FlagTrack("t-dry", "notbilingual", true, false); !ok || err != nil {
		t.Fatalf("真跑应成功，实际 ok=%v err=%v", ok, err)
	}
	manual := fix.ManualOf(appTrackObj("t-dry"))
	if manual["notbilingual"] != true || manual["notbilingual_sig"] == "" {
		t.Fatalf("标记没落盘或缺歌词指纹：%v", manual)
	}
}

func TestFlagTrackClearRemovesManualMarks(t *testing.T) {
	base := writeSingleTrackFixture(t, "t-flagclear", true)
	rec := core.CopyObj(base)
	rec["manual"] = map[string]any{"perfect": true, "instrumental": true, "notbilingual": true}
	if err := appSaveTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("写入带标记的曲目失败：%v", err)
	}
	s := New()

	for _, flag := range []string{"perfect", "notbilingual"} {
		if _, _, _, _, ok, err := s.FlagTrack("t-flagclear", flag, false, false); !ok || err != nil {
			t.Fatalf("取消 %s 应成功，实际 ok=%v err=%v", flag, ok, err)
		}
	}
	manual := fix.ManualOf(appTrackObj("t-flagclear"))
	if manual["perfect"] == true || manual["notbilingual"] == true {
		t.Fatalf("取消标记没落盘：%v", manual)
	}
	if manual["instrumental"] != true {
		t.Fatalf("取消 perfect/notbilingual 不该连带清掉 instrumental：%v", manual)
	}
}
