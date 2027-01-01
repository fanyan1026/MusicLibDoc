package httpapi

// 「使用这份歌词」后来源标记必须跟着换：lrc_trans 描述的是当前这份正文有没有
// 合入平台官方译文。上一版只在下载任务里写它，手动换歌词这条路径沿用旧值，
// 手工换进来的原词会被当成「有官方译文」的强证据。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func saveHTTPTestTracks(recs, bases []map[string]any) error {
	return library.Tracks.SaveTracks(codec.TracksFromObj(recs), codec.TracksFromObj(bases))
}

func httpTestTrackObj(id string) map[string]any {
	tr, ok := library.Tracks.GetTrack(id)
	if !ok {
		return nil
	}
	return codec.Obj(tr)
}

func lyricSaveFixture(t *testing.T, name string, staleTrans interface{}) (map[string]any, map[string]any, map[string]any) {
	t.Helper()
	httpapiEnv(t)
	cfg := store.LoadConfig()
	dir := t.TempDir()
	cfg["music_dirs"] = []interface{}{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)
	audio := filepath.Join(dir, name+".mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 曲目 id 必须用扫描侧推导值：applyLyricSave 走 RecheckTrack，复检结果按
	// TrackID(path) 重建 id，手写的 id 会落成一条对不上的幽灵记录。
	rec := map[string]any{"id": scan.TrackID(audio), "name": "歌", "path": audio, "lrc_trans": staleTrans}
	if err := saveHTTPTestTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	return rec, core.CopyObj(rec), store.LoadConfig()
}

func testLyricConfig(cfg map[string]any) jobs.LyricConfig {
	c := lyricRuntimeConfigSnapshot(store.ConfigFromObj(cfg))
	c.Bi = core.Str(cfg["bi"])
	return c
}

func TestApplyLyricSaveRefreshesTransFlag(t *testing.T) {
	cases := []struct {
		name  string
		stale interface{}
		hit   bool
	}{
		{"旧记录说有译文，新候选没有", true, false},
		{"旧记录说没有译文，新候选有", false, true},
		{"旧记录未知，新候选有", nil, true},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, base, cfg := lyricSaveFixture(t, "lyr"+string(rune('a'+i)), c.stale)
			tid := core.Str(rec["id"])
			j := jobs.Default.NewJob("写入歌词", "save")
			j.SetTotal(1)
			hit := &core.Candidate{Source: "netease", Text: "[00:01.00]hello\n", Trans: c.hit}
			jobs.ApplyLyricSave(j, tid, codec.TrackFromObj(rec), codec.TrackFromObj(base), hit, false, testLyricConfig(cfg), core.LyricWriteOptions{})

			got := httpTestTrackObj(tid)
			if got == nil {
				t.Fatal("曲目记录丢了")
			}
			if v, ok := got["lrc_trans"].(bool); !ok || v != c.hit {
				t.Fatalf("lrc_trans 应更新为本次候选的值 %v，实际 %v", c.hit, got["lrc_trans"])
			}
			if core.Str(got["lrc_path"]) == "" {
				t.Fatalf("歌词路径没落库：%v", got)
			}
		})
	}
}

func TestApplyLyricSaveDryRunKeepsRecordClean(t *testing.T) {
	rec, base, cfg := lyricSaveFixture(t, "lyrdry", true)
	tid := core.Str(rec["id"])
	j := jobs.Default.NewJob("写入歌词", "save")
	j.SetTotal(1)
	jobs.ApplyLyricSave(j, tid, codec.TrackFromObj(rec), codec.TrackFromObj(base),
		&core.Candidate{Source: "netease", Text: "[00:01.00]hello\n", Trans: false}, true, testLyricConfig(cfg), core.LyricWriteOptions{})

	if v, ok := httpTestTrackObj(tid)["lrc_trans"].(bool); !ok || !v {
		t.Fatalf("预检不该改曲库里的来源标记：%v", httpTestTrackObj(tid)["lrc_trans"])
	}
}

// 候选只有说明文字时按纯音乐处理：写占位歌词，来源标记必须清掉——占位歌词
// 里没有任何译文，留着 true 会让下次扫描把它当双语强证据。
func TestApplyNoTimelineLyricClearsTransFlag(t *testing.T) {
	rec, _, cfg := lyricSaveFixture(t, "lyrinst", true)
	tid := core.Str(rec["id"])
	j := jobs.Default.NewJob("写入歌词", "save")
	j.SetTotal(1)
	jobs.ApplyNoTimelineLyric(j, tid, codec.TrackFromObj(rec), codec.TrackFromObj(rec), false, testLyricConfig(cfg))

	got := httpTestTrackObj(tid)
	if got == nil {
		t.Fatal("曲目记录丢了")
	}
	if _, ok := got["lrc_trans"]; ok {
		t.Fatalf("占位歌词不该继续带来源标记：%v", got["lrc_trans"])
	}
	track := codec.TrackFromObj(got)
	if manual := fix.ManualOf(&track); manual == nil || !manual.Instrumental {
		t.Fatalf("应已标记纯音乐：%+v", manual)
	}
}

// 前端带回候选正文时必须直接采用，不能为了确认候选再联网检索一次。
func TestPickLyricCandidateUsesProvidedText(t *testing.T) {
	rec := codec.TrackFromObj(map[string]any{"id": "t1", "title": "晴天", "artist": "周杰伦"})
	text := "[00:01.00]故事的小黄花"
	hit, ok := app.New().Lyrics.PickLyricCandidate(rec, store.ConfigFromObj(map[string]any{}), map[string]any{
		"source": "netease", "id": "n1", "text": text,
	})
	if !ok || hit == nil || hit.Source != "netease" || hit.ID != "n1" || hit.Text != text {
		t.Fatalf("应直接采用前端带回的候选正文：%#v, ok=%v", hit, ok)
	}
}

// 占位歌词写不进去（目录被同名文件/目录占住）时，「使用这份歌词」不能按
// 「已按纯音乐处理」收尾：任务状态要是 error、阶段码 inst_write_failed，
// 曲库记录保持原样（lrc_trans 不清、不标记纯音乐）。
func TestApplyNoTimelineLyricWriteFailureFailsJob(t *testing.T) {
	rec, _, cfg := lyricSaveFixture(t, "lyrinstfail", true)
	tid := core.Str(rec["id"])
	audio := core.Str(rec["path"])
	// 目标占位歌词路径被同名目录占住，写盘必然失败。
	if err := os.Mkdir(strings.TrimSuffix(audio, filepath.Ext(audio))+".lrc", 0o755); err != nil {
		t.Fatal(err)
	}
	j := jobs.Default.NewJob("写入歌词", "save")
	j.SetTotal(1)
	jobs.ApplyNoTimelineLyric(j, tid, codec.TrackFromObj(rec), codec.TrackFromObj(rec), false, testLyricConfig(cfg))

	if j.GetStatus() != "error" {
		t.Fatalf("占位歌词写入失败时任务应以 error 结束，实际 %q", j.GetStatus())
	}
	if j.MessageCode != "inst_write_failed" {
		t.Fatalf("阶段码应为 inst_write_failed，实际 %q（%s）", j.MessageCode, j.Message)
	}
	got := httpTestTrackObj(tid)
	if v, ok := got["lrc_trans"].(bool); !ok || !v {
		t.Fatalf("失败时不该清除 lrc_trans：%v", got["lrc_trans"])
	}
	track := codec.TrackFromObj(got)
	if manual := fix.ManualOf(&track); manual != nil && manual.Instrumental {
		t.Fatalf("失败时不该落库纯音乐标记：%+v", manual)
	}
	if p := core.Str(got["lrc_path"]); p != "" {
		t.Fatalf("失败时不该写入 lrc_path：%q", p)
	}
}
