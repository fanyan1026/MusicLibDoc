package main

import (
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestAnalyzeDirectLyricPrefersLocalDuration(t *testing.T) {
	// 平台曲目 240s，本地剪辑版 100s；歌词最后一行在 90s。
	// 用平台时长算会判覆盖不足，用本地时长才算覆盖正常。
	text := "[00:00.00]1\n[00:10.00]2\n[00:20.00]3\n[00:30.00]4\n[00:40.00]5\n" +
		"[00:50.00]6\n[00:60.00]7\n[00:70.00]8\n[00:80.00]9\n[00:90.00]10"
	track := Obj{"duration": 100.0}

	if q := core.AnalyzeLyric(text, track, 240.0); core.TimelineOK(q) {
		t.Fatalf("平台时长应判覆盖不足，实际 coverage=%.2f tail=%.1f", q.Coverage, q.TailGap)
	}
	q := match.AnalyzeDirectLyric(text, track, 240.0)
	if !core.TimelineOK(q) {
		t.Fatalf("本地时长应判覆盖正常，实际 coverage=%.2f tail=%.1f", q.Coverage, q.TailGap)
	}
	if q.Duration != 100.0 {
		t.Fatalf("评估应使用本地时长 100，实际 %v", q.Duration)
	}
}

func TestAnalyzeDirectLyricFallsBackToPlatformDuration(t *testing.T) {
	text := "[00:00.00]1\n[00:90.00]2"
	track := Obj{}
	q := match.AnalyzeDirectLyric(text, track, 240.0)
	if q.Duration != 240.0 {
		t.Fatalf("本地时长缺失时应回退平台时长 240，实际 %v", q.Duration)
	}
}

func TestApplyLyricReviewMarksAndClears(t *testing.T) {
	rec := Obj{}
	jobs.ApplyLyricReview(rec, &match.PickResult{How: "direct_lowcov", Quality: Quality{Coverage: 0.4, TailGap: 75}})
	if core.Str(rec["lyric_review"]) == "" {
		t.Fatalf("覆盖不足的直取结果应写入待确认标记")
	}
	jobs.ApplyLyricReview(rec, &match.PickResult{How: "direct"})
	if _, ok := rec["lyric_review"]; ok {
		t.Fatalf("正常直取结果应清除旧的待确认标记")
	}
}

func TestSingleTrackScoreNormalizesChineseScripts(t *testing.T) {
	tests := []struct {
		name  string
		track Obj
		cand  Candidate
	}{
		{
			name: "本地繁体标签和简体文件名匹配平台简体",
			track: Obj{"name": "01 恒星的恒心 - 苏打绿.flac", "title": "恆星的恆心",
				"artist": "蘇打綠", "duration": 200.0},
			cand: Candidate{Title: "恒星的恒心", Artist: "苏打绿", Duration: 200.0},
		},
		{
			name: "本地简体标签和繁体文件名匹配平台繁体",
			track: Obj{"name": "01 恆星的恆心 - 蘇打綠.flac", "title": "恒星的恒心",
				"artist": "苏打绿", "duration": 200.0},
			cand: Candidate{Title: "恆星的恆心", Artist: "蘇打綠", Duration: 200.0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := core.ScoreCandidatePy(tt.track, &tt.cand); got != 100 {
				t.Fatalf("繁简一致的标题、歌手和时长得分 = %.1f，应为 100", got)
			}
		})
	}
}

func TestTrackSlotMapNormalizesChineseScripts(t *testing.T) {
	tracks := []Obj{
		{"id": "local-1", "title": "恆星的恆心", "track_no": "1"},
		{"id": "local-2", "title": "时光机", "track_no": "2"},
	}
	meta := Obj{
		"songs": []interface{}{"恒星的恒心", "時光機"},
		"songs_meta": []interface{}{
			Obj{"id": "remote-1", "name": "恒星的恒心"},
			Obj{"id": "remote-2", "name": "時光機"},
		},
	}
	got, kind := albummeta.TrackSlotMap(tracks, meta)
	if kind != "strong" || len(got) != len(tracks) {
		t.Fatalf("繁简曲名应全部强匹配，kind=%q map=%v", kind, got)
	}
	for id, want := range map[string]string{"local-1": "remote-1", "local-2": "remote-2"} {
		if got[id]["song_id"] != want {
			t.Errorf("%s 对应平台 id = %q，应为 %q", id, got[id]["song_id"], want)
		}
	}
}

func TestTrackSearchVariantsAddsSimplifiedFallback(t *testing.T) {
	track := Obj{
		"title": "恆星的恆心", "name": "01 恆星的恆心.flac",
		"artist": "蘇打綠", "album": "時光機", "duration": 200.0,
	}
	variants := core.TrackSearchVariants(track)
	if len(variants) != 2 {
		t.Fatalf("繁体检索参数应包含原文和简体两组，实际 %d 组", len(variants))
	}
	if variants[0]["title"] != "恆星的恆心" || track["title"] != "恆星的恆心" {
		t.Fatal("生成简体参数时不应修改原始曲目")
	}
	for key, want := range map[string]string{
		"title": "恒星的恒心", "name": "01 恒星的恒心.flac", "artist": "苏打绿", "album": "时光机",
	} {
		if variants[1][key] != want {
			t.Errorf("简体参数 %s = %q，应为 %q", key, variants[1][key], want)
		}
	}
	if got := core.TrackSearchVariants(Obj{"title": "恒星的恒心", "artist": "苏打绿"}); len(got) != 1 {
		t.Fatalf("简体曲目不应重复生成相同检索参数，实际 %d 组", len(got))
	}
}

func TestLyricVerificationNormalizesChineseScripts(t *testing.T) {
	local := "[00:00.00]恆星的恆心\n[00:01.00]時光機"
	remote := "[00:00.00]恒星的恒心\n[00:01.00]时光机"
	if got := jobs.LyricSimilarityPy(local, remote); got != 1 {
		t.Fatalf("仅繁简不同的歌词相似度 = %.2f，应为 1", got)
	}
	if !jobs.BodyMentionsPy(remote, "恆星的恆心") {
		t.Fatal("平台简体正文应能命中本地繁体歌名")
	}
}

func TestRefineSlotsByDurationKeepsUniqueOwners(t *testing.T) {
	tracks := []Obj{
		{"id": "A", "title": "Song", "duration": 121.0, "track_no": "1"},
		{"id": "B", "title": "Song", "duration": 99.0, "track_no": "2"},
		{"id": "C", "title": "Song", "duration": 99.0, "track_no": "3"},
	}
	meta := Obj{
		"songs": []interface{}{"Song", "Song", "Song"},
		"songs_meta": []interface{}{
			Obj{"id": "r1", "name": "Song", "duration": 100.0},
			Obj{"id": "r2", "name": "Song", "duration": 110.0},
			Obj{"id": "r3", "name": "Song", "duration": 120.0},
		},
	}
	got, _ := albummeta.TrackSlotMap(tracks, meta)
	if len(got) != 3 {
		t.Fatalf("槽位映射数量 = %d，应为 3：%v", len(got), got)
	}
	seenNo := map[int]string{}
	seenRemote := map[string]string{}
	for _, localID := range []string{"A", "B", "C"} {
		slot := got[localID]
		no := int(core.NumOr(slot["no"], 0))
		remoteID := core.Str(slot["song_id"])
		if no < 1 || no > 3 || remoteID == "" {
			t.Fatalf("%s 的槽位无效：%v", localID, slot)
		}
		if other, dup := seenNo[no]; dup {
			t.Fatalf("%s 与 %s 重复占用槽位 %d：%v", localID, other, no, got)
		}
		if other, dup := seenRemote[remoteID]; dup {
			t.Fatalf("%s 与 %s 重复占用平台单曲 %s：%v", localID, other, remoteID, got)
		}
		seenNo[no], seenRemote[remoteID] = localID, localID
	}
}

func TestOverlapTitlesMatchesOneToOneExactFirst(t *testing.T) {
	tests := []struct {
		name             string
		local, remote    []string
		wantHit          int
		wantLoc, wantRem float64
	}{
		{name: "重复本地不能重复消费平台", local: []string{"Song", "Song"}, remote: []string{"Song"}, wantHit: 1, wantLoc: 0.5, wantRem: 1},
		{name: "精确匹配优先于模糊匹配", local: []string{"Song", "Song Live"}, remote: []string{"Song Live"}, wantHit: 1, wantLoc: 0.5, wantRem: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hit, loc, rem := albummeta.OverlapTitles(tt.local, tt.remote)
			if hit != tt.wantHit || loc != tt.wantLoc || rem != tt.wantRem || rem > 1 {
				t.Fatalf("overlap = (%d, %.2f, %.2f)，应为 (%d, %.2f, %.2f)", hit, loc, rem, tt.wantHit, tt.wantLoc, tt.wantRem)
			}
		})
	}
}

func TestUniqAlbumsByNameIncludesArtist(t *testing.T) {
	items := []albummeta.AlbumItem{
		{Source: "网易云", ID: "1", Name: "Album", Artist: "Artist A", Year: 2024},
		{Source: "网易云", ID: "2", Name: "Album", Artist: "Artist B", Year: 2024},
		{Source: "网易云", ID: "3", Name: "Album", Artist: "artist-a", Year: 2024},
	}
	got := albummeta.UniqAlbumsByName(items)
	if len(got) != 2 || got[0].ID != "1" || got[1].ID != "2" {
		t.Fatalf("同名不同艺人不应被去重：%+v", got)
	}
}

func TestMergeResolvedAlbumChangesSkipsConcurrentManual(t *testing.T) {
	manual := Obj{"name": "人工专辑", "manual": true}
	cur := Obj{"manual": manual, "auto": Obj{"name": "旧自动专辑", "state": "auto"}}
	changed := Obj{
		"manual": Obj{"name": "覆盖人工"},
		"auto":   Obj{"name": "新自动专辑"},
	}
	items := Obj{"manual": "覆盖人工", "auto": "新自动专辑"}
	albummeta.MergeResolvedAlbumChanges(cur, changed, items)
	if core.Str(cur["manual"].(Obj)["name"]) != "人工专辑" || items["manual"] != "人工专辑" {
		t.Fatalf("最终合并覆盖了并发人工结果：cur=%v items=%v", cur, items)
	}
	if core.Str(cur["auto"].(Obj)["name"]) != "新自动专辑" {
		t.Fatalf("非人工结果仍应更新：%v", cur["auto"])
	}
}

func TestTrackMatchCandidatesHonoursPlatformFilter(t *testing.T) {
	artist := "Platform Filter Regression Artist"
	const limit = 4
	item := albummeta.AlbumItem{Source: "网易云", ID: "net-only", Name: "Album", Artist: artist, Size: 2}
	searchKey := fmt.Sprintf("%s\x00%s\x00%s\x00%d", provider.LabelNetease, artist, "", limit)
	detailKey := "网易云\x00net-only"
	albummeta.AlbumSearchCacheMu.Lock()
	albummeta.AlbumSearchCache[searchKey] = albummeta.AlbumSearchHit{At: time.Now(), Items: []albummeta.AlbumItem{item}}
	albummeta.AlbumSearchCacheMu.Unlock()
	albummeta.AlbumDetailCacheMu.Lock()
	albummeta.AlbumDetailCache[detailKey] = albummeta.AlbumDetailHit{At: time.Now(), Det: &albummeta.AlbumDetail{
		Name: "Album", Artist: artist, Size: 2,
		Songs: []string{"First Song", "Second Song"},
	}}
	albummeta.AlbumDetailCacheMu.Unlock()
	defer func() {
		albummeta.AlbumSearchCacheMu.Lock()
		delete(albummeta.AlbumSearchCache, searchKey)
		albummeta.AlbumSearchCacheMu.Unlock()
		albummeta.AlbumDetailCacheMu.Lock()
		delete(albummeta.AlbumDetailCache, detailKey)
		albummeta.AlbumDetailCacheMu.Unlock()
	}()
	got := albummeta.TrackMatchCandidates(Obj{}, artist, []string{"First Song", "Second Song"}, 2, limit, 8, []string{"网易云"})
	if len(got) != 1 || core.Str(got[0]["source"]) != "网易云" || core.Str(got[0]["id"]) != "net-only" {
		t.Fatalf("平台限定被回退候选绕过：%v", got)
	}
	if albummeta.AlbumPlatformAllowed([]string{"网易云"}, "QQ音乐") {
		t.Fatal("网易云限定不应允许 QQ 初始回退")
	}
}

func TestParseQQMusicuAlbumDetailReadsDuration(t *testing.T) {
	body := []byte(`{"req_0":{"data":{"basicInfo":{"albumName":"Album","publishDate":"2024-01-02"},"songList":[{"name":"Song","mid":"m1","interval":123.456}]}}}`)
	det := provider.ParseQQMusicuAlbumDetail(body)
	if det == nil || len(det.SongsMeta) != 1 {
		t.Fatalf("QQ 专辑详情解析失败：%+v", det)
	}
	if det.SongsMeta[0].ID != "m1" || det.SongsMeta[0].Duration != 123.46 {
		t.Fatalf("QQ 单曲时长未解析：%+v", det.SongsMeta[0])
	}
}

func TestScoreCandidateCanonicalizesLanguageTags(t *testing.T) {
	tests := []struct {
		local, candidate, mismatch string
	}{
		{local: "Song (英文)", candidate: "Song (English)", mismatch: "Song (日语)"},
		{local: "Song (国语)", candidate: "Song (Mandarin)", mismatch: "Song (日语)"},
		{local: "Song (普通话)", candidate: "Song (Mandarin)", mismatch: "Song (日语)"},
		{local: "Song (中文)", candidate: "Song (Mandarin)", mismatch: "Song (日语)"},
		{local: "Song (日语)", candidate: "Song (Japanese)", mismatch: "Song (英文)"},
		{local: "Song (韩语)", candidate: "Song (Korean)", mismatch: "Song (日语)"},
		{local: "Song (意大利语)", candidate: "Song (Italian)", mismatch: "Song (日语)"},
	}
	for _, tt := range tests {
		t.Run(tt.local+"→"+tt.candidate, func(t *testing.T) {
			cand := Candidate{Title: tt.candidate, Artist: "Artist", Duration: 100}
			track := Obj{"title": tt.local, "artist": "Artist", "duration": 100.0}
			same := core.ScoreCandidatePy(track, &cand)
			track["title"] = tt.mismatch
			mismatch := core.ScoreCandidatePy(track, &cand)
			if want := core.MathRound1(same * 0.7); mismatch != want {
				t.Fatalf("同义语言标签得分 %.1f，异义标签得分 %.1f，应为 %.1f", same, mismatch, want)
			}
		})
	}
}
