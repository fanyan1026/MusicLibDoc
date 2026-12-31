package match

// PickLyric / 槽位缓存 / 联网别名建议的路径测试。
//
// 这里只覆盖「不联网」的分支：直取路径在没有歌词正文时必须返回 nil 且
// 打 warn（不能静默降级成按歌名换源）；无候选时必须返回 nil 并说明最高分。
// 需要真实平台响应的分支（搜索打分、直取成功）不在单测范围内。

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// libraryBuilderForTest / setLibraryViewForTest / restoreLibraryBuilder 直接替换
// 装配层注入的曲库视图构建器：这两个函数只读曲库视图，替换后无需真实曲库。
func libraryBuilderForTest() func() store.LibraryPayload {
	return store.LibraryCache().SetLibraryBuilder(nil)
}

func restoreLibraryBuilder(b func() store.LibraryPayload) {
	store.LibraryCache().SetLibraryBuilder(b)
	store.LibraryCache().Reset()
}

func setLibraryViewForTest(v map[string]any) {
	store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload { return store.LibraryPayload(v) })
	store.LibraryCache().Reset()
}

// captureLog 收集 pick 过程中打的日志，用于断言「为什么选中/放弃」而不是只看返回值。
func captureLog() (func(string, string), *[]string) {
	var lines []string
	return func(level, msg string) { lines = append(lines, level+"|"+msg) }, &lines
}

// 直取路径：槽位指向的单曲拿不到正文（源不在歌词源列表里）时，必须返回 nil。
// 之前这条分支会退回搜索，导致「平台曲目表已对齐」的语义被破坏。
func TestPickLyricDirectWithoutTextReturnsNil(t *testing.T) {
	track := model.Track{ID: "t1", AlbumID: "a1", Name: "歌", Duration: 200}
	// source 用一个不认识平台名：EnsureLyricEx 对未知源返回空正文 + 无错误。
	albumMeta := map[string]model.Album{"a1": {Source: "未知平台"}}
	slot := &Slot{SongID: "123", Title: "歌", No: 1, Duration: 200}
	logf, lines := captureLog()

	if got := PickLyric(track, testRuntime(nil), slot, albumMeta, logf, 0, 0, false); got != nil {
		t.Fatalf("没有正文时不应返回候选：%#v", got)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "不按歌名换源") {
		t.Fatalf("应记录「不按歌名换源」的 warn，实际 %v", *lines)
	}
	if !strings.HasPrefix((*lines)[0], "warn|") {
		t.Fatalf("该分支必须是 warn 级：%v", *lines)
	}
}

// trusted=true 时不再要求最低匹配分；直接给槽位也必须走同一条「无正文」判断。
func TestPickLyricDirectTrustedSkipsMinScore(t *testing.T) {
	track := model.Track{ID: "t1", AlbumID: "a1", Name: "歌"}
	albumMeta := map[string]model.Album{"a1": {Source: "未知平台"}}
	slot := &Slot{SongID: "9", Title: "歌", No: 2}
	if got := PickLyric(track, testRuntime(map[string]any{"min_match_score": 90}), slot, albumMeta, nil, 3, 4, true); got != nil {
		t.Fatalf("trusted 直取无正文也应返回 nil：%#v", got)
	}
}

// trusted 只影响直取，不影响按歌名检索（槽位缺 song_id）时的最低匹配分门槛。
func TestTrustedPickerStillEnforcesMinScoreOnSearch(t *testing.T) {
	if p := newPicker(model.Track{}, testRuntime(map[string]any{"min_match_score": 80}), nil, nil, 3, 4, true); p.minScore != 80 {
		t.Fatalf("trusted=true 时 search 的 minScore 应为 80，实际 %d", p.minScore)
	}
	if p := newPicker(model.Track{}, testRuntime(nil), nil, nil, 3, 4, true); p.minScore != 65 {
		t.Fatalf("未配置 min_match_score 时默认应为 65，实际 %d", p.minScore)
	}
}

// 没有槽位且所有歌词源都被关掉时不应发起任何请求，只返回 nil + 解释日志。
func TestPickLyricNoCandidatesWithoutProviders(t *testing.T) {
	cfg := map[string]any{"providers": map[string]any{"netease": false, "qq": false}, "lrclib": map[string]any{"enabled": false}}
	track := model.Track{ID: "t1", Title: "晴天", Artist: "周杰伦", Duration: 269}
	logf, lines := captureLog()

	if got := PickLyric(track, testRuntime(cfg), nil, nil, logf, 3, 4, false); got != nil {
		t.Fatalf("没有任何候选时不应返回结果：%#v", got)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "未找到可信匹配") {
		t.Fatalf("应说明未找到可信匹配，实际 %v", *lines)
	}
}

// AnalyzeDirectLyric 必须优先用本地音频时长：本地是剪辑版时用平台时长会把
// 覆盖率算高，从而把不合格歌词误判为 TimelineOK。
func TestAnalyzeDirectLyricPrefersLocalDuration(t *testing.T) {
	text := "[00:01.00]a\n[00:30.00]b\n[00:59.00]c"
	track := model.Track{Duration: 60}
	q := AnalyzeDirectLyric(text, track, 600)
	if !q.Sync {
		t.Fatalf("有时间轴应判定 Sync：%#v", q)
	}
	if q.Duration != 60 {
		t.Fatalf("应使用本地时长 60，实际 %.0f", q.Duration)
	}
	if !core.TimelineOK(q) {
		t.Fatalf("60 秒音频配 59 秒末行应铺满时间轴：%#v", q)
	}

	// 本地时长为 0（老数据没记时长）时才退回平台时长。
	q = AnalyzeDirectLyric(text, model.Track{}, 600)
	if q.Duration != 600 {
		t.Fatalf("本地无时长应退回平台时长，实际 %.0f", q.Duration)
	}
	if core.TimelineOK(q) {
		t.Fatalf("600 秒音频配 59 秒末行不应判定铺满：%#v", q)
	}
}

// 槽位缓存：同一专辑只算一次 TrackSlotMap；Reset 之后必须重算，
// 否则曲库被整体替换后会一直用旧槽位。
func TestSlotCacheReusesAndResets(t *testing.T) {
	t.Cleanup(func() {
		trackList, loadAlbumMeta, TrackSlotMap = nil, nil, nil
		AlbumCalcCacheReset()
	})
	AlbumCalcCacheReset()

	calls := 0
	meta := map[string]model.Album{"a1": {
		PlatformID: "100", Source: "网易云", Manual: true,
		Extra: map[string]any{
			"songs":      []interface{}{"歌"},
			"songs_meta": []interface{}{map[string]any{"id": "123", "name": "歌", "duration": 200}},
		},
	}}
	trackList = func() []model.Track {
		return []model.Track{{ID: "t1", AlbumID: "a1", Duration: 200}}
	}
	loadAlbumMeta = func() map[string]model.Album { return meta }
	TrackSlotMap = func(tracks []model.Track, m AlbumMeta) (map[string]*Slot, string) {
		calls++
		return map[string]*Slot{"t1": {No: 1, Title: "歌", SongID: "123", Duration: 200}}, ""
	}

	slot := SlotForTrack(model.Track{ID: "t1", AlbumID: "a1"}, meta)
	if slot == nil || slot.SongID != "123" {
		t.Fatalf("应按曲目取到平台槽位：%#v", slot)
	}
	if !AlbumPerfect(model.Track{ID: "t1", AlbumID: "a1"}, meta) {
		t.Fatal("曲目数与槽位数一致时应判为完美专辑")
	}
	if calls != 1 {
		t.Fatalf("同一专辑只应计算一次槽位表，实际 %d 次", calls)
	}
	if got := SlotForTrack(model.Track{ID: "t2", AlbumID: "a1"}, meta); got != nil {
		t.Fatalf("没有槽位的曲目应返回 nil：%#v", got)
	}
	if calls != 1 {
		t.Fatalf("第二次查询应命中缓存，实际计算 %d 次", calls)
	}

	AlbumCalcCacheReset()
	if SlotForTrack(model.Track{ID: "t1", AlbumID: "a1"}, meta) == nil {
		t.Fatal("Reset 后应重算出槽位")
	}
	if calls != 2 {
		t.Fatalf("Reset 后应重新计算一次，实际 %d 次", calls)
	}
}

// 同一专辑并发取槽位只计算一次：等待者复用首个结果而不是各自重跑 TrackSlotMap。
func TestSlotCacheSingleflightConcurrent(t *testing.T) {
	t.Cleanup(func() {
		trackList, loadAlbumMeta, TrackSlotMap = nil, nil, nil
		AlbumCalcCacheReset()
	})
	AlbumCalcCacheReset()
	entered := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	meta := map[string]model.Album{"a1": {
		PlatformID: "100", Source: "网易云", Manual: true,
		Extra: map[string]any{
			"songs":      []interface{}{"歌"},
			"songs_meta": []interface{}{map[string]any{"id": "123", "name": "歌", "duration": 200}},
		},
	}}
	trackList = func() []model.Track { return []model.Track{{ID: "t1", AlbumID: "a1"}} }
	TrackSlotMap = func(tracks []model.Track, m AlbumMeta) (map[string]*Slot, string) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			close(entered)
			<-release
		}
		return map[string]*Slot{"t1": {SongID: "123"}}, ""
	}
	var wg sync.WaitGroup
	results := make([]*Slot, 8)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = SlotForTrack(model.Track{ID: "t1", AlbumID: "a1"}, meta)
		}(i)
	}
	<-entered
	close(release)
	wg.Wait()
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("并发同专辑只应计算一次，实际 %d 次", got)
	}
	for i, s := range results {
		if s == nil || s.SongID != "123" {
			t.Fatalf("第 %d 个并发请求应拿到同一槽位结果：%#v", i, s)
		}
	}
}

// 未 trusted 的专辑不给槽位：人工核对过的专辑版本才对得上单曲。
func TestSlotForTrackUntrustedAlbumReturnsNil(t *testing.T) {
	t.Cleanup(func() {
		trackList, loadAlbumMeta, TrackSlotMap = nil, nil, nil
		AlbumCalcCacheReset()
	})
	AlbumCalcCacheReset()
	trackList = func() []model.Track { return []model.Track{{ID: "t1", AlbumID: "a2"}} }
	TrackSlotMap = func(tracks []model.Track, m AlbumMeta) (map[string]*Slot, string) {
		return map[string]*Slot{"t1": {SongID: "123"}}, ""
	}
	meta := map[string]model.Album{"a2": {Extra: map[string]any{
		"state":      "review",
		"songs":      []interface{}{"歌"},
		"songs_meta": []interface{}{map[string]any{"id": "123"}},
	}}}
	if got := SlotForTrack(model.Track{ID: "t1", AlbumID: "a2"}, meta); got != nil {
		t.Fatalf("未确认的专辑版本不应给槽位：%#v", got)
	}
	if AlbumPerfect(model.Track{ID: "t1", AlbumID: "a2"}, meta) {
		t.Fatal("未确认的专辑版本不应判为完美")
	}
}

// ChooseForTrack 串起「读专辑表 → 取槽位 → 判 trusted → 选歌词」；
// 没有可直取正文时也应稳定返回 nil 而不是 panic。
func TestChooseForTrackWithoutLyricText(t *testing.T) {
	t.Cleanup(func() {
		trackList, loadAlbumMeta, TrackSlotMap = nil, nil, nil
		AlbumCalcCacheReset()
	})
	AlbumCalcCacheReset()
	trackList = func() []model.Track {
		return []model.Track{{ID: "t1", AlbumID: "a3", Name: "歌", Duration: 200}}
	}
	loadAlbumMeta = func() map[string]model.Album {
		return map[string]model.Album{"a3": {
			PlatformID: "1", Source: "未知平台", Manual: true,
			Extra: map[string]any{
				"songs":      []interface{}{"歌"},
				"songs_meta": []interface{}{map[string]any{"id": "55", "name": "歌", "duration": 200}},
			},
		}}
	}
	TrackSlotMap = func(tracks []model.Track, m AlbumMeta) (map[string]*Slot, string) {
		return map[string]*Slot{"t1": {No: 1, Title: "歌", SongID: "55", Duration: 200}}, ""
	}
	cfg := map[string]any{"providers": map[string]any{"netease": false, "qq": false}}

	if got := ChooseForTrack(model.Track{ID: "t1", AlbumID: "a3"}, testRuntime(cfg), nil); got != nil {
		t.Fatalf("平台直取不到正文时应返回 nil：%#v", got)
	}
}

// collectLocalArtists 只保留归一后唯一的艺人，并跳过「群星/其他」这类占位名。
// 曲库为空时应返回空列表而不是 nil panic。
func TestCollectLocalArtistsFromLibraryView(t *testing.T) {
	oldBuilder := libraryBuilderForTest()
	t.Cleanup(func() { restoreLibraryBuilder(oldBuilder) })

	setLibraryViewForTest(map[string]any{"artists": []map[string]any{
		{"name": "周杰伦", "album_count": 9},
		{"name": " 周杰伦 ", "album_count": 3}, // 归一后同名，保留专辑数更多的写法
		{"name": "群星", "album_count": 2},
		{"name": "", "album_count": 1},
		{"name": "Taylor Swift", "album_count": 5},
	}})

	got := collectLocalArtists()
	if len(got) != 2 {
		t.Fatalf("应只剩 2 位有效艺人，实际 %d：%#v", len(got), got)
	}
	if got[0].Name != "周杰伦" || got[0].Albums != 9 {
		t.Fatalf("应按专辑数降序且保留专辑数更多的写法：%#v", got)
	}
	if got[1].Name != "Taylor Swift" {
		t.Fatalf("第二位应为 Taylor Swift：%#v", got)
	}
}

// 曲库没有艺人时联网别名建议必须直接返回空结果（不发起任何请求），
// 并把 note/note_code 填好供前端展示。
func TestSuggestOnlineAliasesWithEmptyLibrary(t *testing.T) {
	oldBuilder := libraryBuilderForTest()
	t.Cleanup(func() { restoreLibraryBuilder(oldBuilder) })
	setLibraryViewForTest(map[string]any{})

	out := SuggestOnlineArtistAliasesWithCfg(testRuntime(nil), context.Background())
	if core.NumOr(out["checked"], -1) != 0 || core.NumOr(out["requested"], -1) != 0 {
		t.Fatalf("没有艺人时 checked/requested 都应为 0：%#v", out)
	}
	if core.NumOr(out["suggested"], -1) != 0 {
		t.Fatalf("没有艺人时不应生成建议：%#v", out)
	}
	if out["timed_out"] != false {
		t.Fatalf("不应误报超时：%#v", out["timed_out"])
	}
	if code := core.Str(out["note_code"]); code != "alias_lookup_note" {
		t.Fatalf("note_code=%q，应为 alias_lookup_note", code)
	}
	if note := core.Str(out["note"]); !strings.Contains(note, "0/0") {
		t.Fatalf("note 应带上查询进度，实际 %q", note)
	}
	if groups, ok := out["groups"].([]map[string]any); ok && len(groups) != 0 {
		t.Fatalf("不应有分组：%v", groups)
	}
}
