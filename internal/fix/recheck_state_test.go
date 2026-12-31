package fix

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

// 复检只重算文件状态：扫描/人工/联网核对阶段写入的归并、无损结论、人工备注
// 与歌词比对结论都不能丢；歌词未变时比对存疑还必须重新挂回问题列表。
func TestRecheckTrackPreservesDerivedStateAndReappliesCompare(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.flac")
	// 最小可读 FLAC：标记 + 最后一个（仅）STREAMINFO 元数据块。
	flac := append([]byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}, make([]byte, 34)...)
	if err := os.WriteFile(audio, flac, 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "a.lrc")
	lrcText := "[00:01.00]第一句\n[00:03.00]第二句\n"
	if err := os.WriteFile(lrc, []byte(lrcText), 0o644); err != nil {
		t.Fatal(err)
	}
	sig := core.Md5Hex([]byte(lrcText))
	rec := model.Track{
		ID:       "t1",
		Path:     audio,
		LrcPath:  lrc,
		AlbumID:  "a1",
		ArtistID: "ar1",
		Extra:    map[string]any{"plugin_flag": "keep", "nested": []any{"a", "b"}},
	}
	rec.ManualState = &model.Manual{
		Instrumental: true,
		NotBilingual: true, NotBilingualSig: sig,
		Perfect: true, PerfectSig: sig,
	}
	rec.Compare = &state.Compare{
		Verdict: "doubt",
		Sig:     sig,
		Cov:     0.5,
		Source:  "qq",
		At:      123,
	}
	rec.Lossless = &state.Lossless{
		Level:    "lossy",
		CutoffHz: 16000,
		Reasons:  []string{"cutoff"},
		At:       456,
	}
	rec.SetFlagsAt(789)

	got := RecheckTrack(rec, lrc, model.LyricConfig{})
	if got.AlbumID != "a1" || got.ArtistID != "ar1" {
		t.Fatalf("归并字段丢失：%q %q", got.AlbumID, got.ArtistID)
	}
	if got.Compare == nil || got.Compare.Verdict != "doubt" || got.Compare.Cov != 0.5 || got.Compare.Source != "qq" {
		t.Fatalf("歌词比对结论丢失：%#v", got.Compare)
	}
	if got.Lossless == nil || got.Lossless.Level != "lossy" || got.Lossless.CutoffHz != 16000 || len(got.Lossless.Reasons) != 1 {
		t.Fatalf("无损结论丢失：%#v", got.Lossless)
	}
	if !got.HasFlagsAt() || got.FlagsAt != 789 {
		t.Fatalf("FlagsAt 丢失：has=%v v=%d", got.HasFlagsAt(), got.FlagsAt)
	}
	if !got.Instrumental || !got.NotBilingual || !got.Perfect || got.NotBilingualNote != "" || got.PerfectNote != "" {
		t.Fatalf("人工标记/备注应按当前歌词指纹重建：%#v", got)
	}
	if got.ManualState == nil || !got.ManualState.Instrumental || !got.ManualState.NotBilingual || !got.ManualState.Perfect {
		t.Fatalf("原始人工声明丢失：%#v", got.ManualState)
	}
	if got.Extra["plugin_flag"] != "keep" {
		t.Fatalf("Extra 未知字段丢失：%v", got.Extra)
	}
	// 深拷贝：复检结果不能与旧记录共享嵌套引用。
	if arr, ok := got.Extra["nested"].([]any); ok && len(arr) > 0 {
		arr[0] = "changed"
	}
	if orig := rec.Extra["nested"].([]any); orig[0] != "a" {
		t.Fatalf("Extra 应深拷贝，旧记录被修改：%v", orig)
	}
	found := false
	for _, is := range got.Issues {
		if is.Code == "lrc_axis_doubt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("歌词未变时复检应重新挂回 lrc_axis_doubt 问题：%#v", got.Issues)
	}
}

// 歌词已变化（指纹失配）时，旧记录里残留的 Perfect/NotBilingual 布尔位不能
// 被手工复制复活，必须由 ApplyManual 统一判失效并写回失效说明。
func TestRecheckTrackDropsStaleManualFlagsAfterLyricChange(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "b.flac")
	flac := append([]byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}, make([]byte, 34)...)
	if err := os.WriteFile(audio, flac, 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "b.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]新歌词\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := model.Track{ID: "t2", Path: audio, LrcPath: lrc}
	rec.ManualState = &model.Manual{
		NotBilingual: true, NotBilingualSig: "old-sig",
		Perfect: true, PerfectSig: "old-sig",
	}
	// 旧记录里可能残留的历史布尔位/备注，复检不应直接沿用。
	rec.NotBilingual = true
	rec.Perfect = true
	rec.NotBilingualNote = "旧备注"
	rec.PerfectNote = "旧备注"

	got := RecheckTrack(rec, lrc, model.LyricConfig{})
	if got.Perfect || got.NotBilingual {
		t.Fatalf("歌词指纹失配后派生标记应失效：%#v", got)
	}
	if got.PerfectNote == "" || got.NotBilingualNote == "" {
		t.Fatalf("失效标记应写入明确说明：%+v %+v", got.PerfectNote, got.NotBilingualNote)
	}
	if got.ManualState == nil || got.ManualState.Perfect || got.ManualState.NotBilingual {
		t.Fatalf("失效声明应从 ManualState 清除：%#v", got.ManualState)
	}
}
