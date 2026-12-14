package albummeta

// 版本比对这一层（resolvePy / albumVersionsPy / TrackMatchCandidates / VersionFit）
// 决定「自动 / 自动换版本 / 待确认」三档结论和版本差额，是专辑核对的核心判定；
// 此前 0%，只有单曲路径和详情抓取被测过。
// 用例沿 albummeta_net_cover_test.go 的做法，把 provider 入口指到本地测试服务器。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// neteaseResolveFixture 同时提供专辑搜索与专辑详情：搜「目标专辑」返回 1 张 3 首的专辑，
// 详情返回与本地曲目表同名同长的三首。
func neteaseResolveFixture() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/search/get/web") ||
			strings.HasSuffix(r.URL.Path, "/api/cloudsearch/pc") {
			_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[
				{"id":3001,"name":"目标专辑","size":3,"publishTime":1104537600000,"artist":{"name":"某人"}}
			]}}`))
			return
		}
		if strings.Contains(r.URL.Path, "/album/3001") {
			_, _ = w.Write([]byte(`{"code":200,"album":{"name":"目标专辑","artist":"某人","size":3,
				"publishTime":1104537600000},
				"songs":[
					{"id":"s1","name":"第一首","dt":200000},
					{"id":"s2","name":"第二首","dt":210000},
					{"id":"s3","name":"第三首","dt":220000}
				]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func TestAlbumMetaPureHelpers(t *testing.T) {
	if !contains([]string{"a", "b"}, "b") {
		t.Fatal("contains 命中失败")
	}
	if contains([]string{"a", "b"}, "c") {
		t.Fatal("contains 不应命中")
	}
	if contains(nil, "a") {
		t.Fatal("空列表不应命中")
	}

	if got := atoi4("2006"); got != 2006 {
		t.Fatalf("atoi4(2006)=%d", got)
	}
	if got := atoi4("2006-05-01"); got != 2006 {
		t.Fatalf("atoi4 应只取前四位：%d", got)
	}
	if got := atoi4("20"); got != 0 {
		t.Fatalf("不足四位应返回 0：%d", got)
	}
	if got := atoi4("abcd"); got != 0 {
		t.Fatalf("非数字应返回 0：%d", got)
	}

	meta := SongsMetaAny([]SongMeta{{ID: "s1", Name: "晴天", Duration: 269}, {ID: "s2", Name: "七里香", Duration: 299}})
	if len(meta) != 2 {
		t.Fatalf("SongsMetaAny 条数 = %d", len(meta))
	}
	m := meta[1].(Obj)
	if m["id"] != "s2" || m["name"] != "七里香" || m["duration"] != 299.0 {
		t.Fatalf("SongsMetaAny 字段错误：%v", m)
	}
	if got := SongsMetaAny(nil); got == nil || len(got) != 0 {
		t.Fatalf("空输入应返回空切片而不是 nil：%v", got)
	}
}

func TestMergeSameVersion(t *testing.T) {
	items := []Obj{
		{"source": "网易云", "name": "目标专辑", "tracks_total": 3, "score": 0.7, "title_hits": 1},
		// 同名同曲目数：合并，并记下双源、取更高分那条的字段
		{"source": "QQ音乐", "name": "目標專輯", "tracks_total": 3, "score": 0.9, "title_hits": 3},
		// 同名但曲目数不同：不合并
		{"source": "网易云", "name": "目标专辑", "tracks_total": 5, "score": 0.6, "title_hits": 0},
		// 曲目数为 0：不参与合并
		{"source": "网易云", "name": "目标专辑", "tracks_total": 0, "score": 0.5, "title_hits": 0},
	}
	out := mergeSameVersion(items)
	if len(out) != 3 {
		t.Fatalf("应合并成 3 条：%v", out)
	}
	first := out[0]
	srcs, _ := first["sources"].([]interface{})
	if len(srcs) != 2 || srcs[0] != "网易云" || srcs[1] != "QQ音乐" {
		t.Fatalf("双源未合并：%v", first["sources"])
	}
	if core.NumOr(first["score"], 0) != 0.9 {
		t.Fatalf("应保留更高分的字段：%v", first["score"])
	}
	if int(core.NumOr(first["title_hits"], 0)) != 3 {
		t.Fatalf("title_hits 应取最大值：%v", first["title_hits"])
	}
	// 原始切片不能被就地改写
	if items[0]["name"] != "目标专辑" {
		t.Fatalf("mergeSameVersion 不应改写输入：%v", items[0])
	}
	if got := mergeSameVersion(nil); got != nil {
		t.Fatalf("空输入应返回 nil：%v", got)
	}
}

func TestAlbumVersionsPyAndResolvePy(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	localTitles := []string{"第一首", "第二首", "第三首"}
	versions := albumVersionsPy(Obj{}, "某人", "目标专辑", localTitles, 3, 8, 16, nil)
	if len(versions) != 1 {
		t.Fatalf("应得到 1 个版本：%v", versions)
	}
	v := versions[0]
	if v["source"] != "网易云" || v["id"] != "3001" || v["name"] != "目标专辑" {
		t.Fatalf("版本字段错误：%v", v)
	}
	if !v["has_detail"].(bool) {
		t.Fatal("抓到曲目表应标记 has_detail")
	}
	if core.NumOr(v["title_hits"], 0) != 3 || core.NumOr(v["title_rate"], 0) != 1.0 {
		t.Fatalf("三首全中：hits=%v rate=%v", v["title_hits"], v["title_rate"])
	}
	if n := int(core.NumOr(v["tracks_total"], 0)); n != 3 {
		t.Fatalf("tracks_total=%d", n)
	}
	if y := int(core.NumOr(v["year"], 0)); y != 2005 {
		t.Fatalf("年份应取发布时间的年份：%d", y)
	}

	// 曲目表 3 首全中、版本数一致 → auto
	meta := resolvePy(Obj{}, "某人", "目标专辑", 3, localTitles)
	if meta == nil {
		t.Fatal("应给出匹配结果")
	}
	if meta["state"] != "auto" || meta["auto"] != true || meta["ambiguous"] != false {
		t.Fatalf("三首全中应为 auto：%v %v %v", meta["state"], meta["auto"], meta["ambiguous"])
	}
	// 名字命中 + 曲目表全中：走「名字」这条主路径（match_by 只有兜底候选才标 tracks）
	if meta["match_by"] != "name" {
		t.Fatalf("按名字命中时应标记 name：%v", meta["match_by"])
	}
	if d := int(core.NumOr(meta["version_diff"], -1)); d != 0 {
		t.Fatalf("版本差额应为 0：%d", d)
	}
	if n := int(core.NumOr(meta["version_count"], 0)); n != 1 {
		t.Fatalf("version_count=%d", n)
	}
	alts, _ := meta["alternatives"].([]interface{})
	if len(alts) != 1 {
		t.Fatalf("alternatives 应包含最优版本：%v", meta["alternatives"])
	}

	// 曲目表只中 1 首，且名字/歌手都对得上 → has_detail 但 title_rate < 0.7，
	// 既不能自动确认也不能算「换版本」，只能进待确认。
	partial := resolvePy(Obj{}, "某人", "目标专辑", 3, []string{"第一首", "别的歌", "另一首"})
	if partial == nil {
		t.Fatal("部分命中也应给出结果")
	}
	if partial["state"] != "review" || partial["ambiguous"] != true {
		t.Fatalf("部分命中应为待确认：%v %v", partial["state"], partial["ambiguous"])
	}

	// 名字线索完全不符（name_score 很低，版本列表被过滤成空）时，退到
	// 「该歌手全部专辑 × 曲目表重合度」兜底：三首全中，仍是 auto。
	fb := resolvePy(Obj{}, "某人", "毫无关系的名字", 3, localTitles)
	if fb == nil {
		t.Fatal("名字不符时应靠曲目表兜底，而不是直接放弃")
	}
	if fb["match_by"] != "tracks" {
		t.Fatalf("兜底候选应标记 tracks：%v", fb["match_by"])
	}
	if fb["state"] != "auto" || fb["id"] != "3001" {
		t.Fatalf("兜底命中应自动确认：%v %v", fb["state"], fb["id"])
	}
	// 歌名完全对不上 → 兜底也拿不到重合度，返回 nil
	if got := resolvePy(Obj{}, "某人", "毫无关系的名字", 3, []string{"甲", "乙", "丙"}); got != nil {
		t.Fatalf("曲目表也对不上应返回 nil：%v", got)
	}
}

func TestTrackMatchCandidates(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	// 专辑名线索不存在（搜索词全空 → albumSearchArtist 用歌手名搜到「目标专辑」），
	// 靠曲目表重合度兜底。
	got := TrackMatchCandidates(Obj{}, "某人", []string{"第一首", "第二首", "第三首"}, 3, 12, 8, nil)
	if len(got) != 1 {
		t.Fatalf("应命中 1 张：%v", got)
	}
	c := got[0]
	if c["match_by"] != "tracks" || c["id"] != "3001" {
		t.Fatalf("兜底候选字段错误：%v", c)
	}
	if core.NumOr(c["title_rate"], 0) != 1.0 {
		t.Fatalf("title_rate=%v", c["title_rate"])
	}
	// 歌名全空 / 歌手为空 → 直接返回 nil，不发请求
	if got := TrackMatchCandidates(Obj{}, "某人", []string{"  ", ""}, 3, 12, 8, nil); got != nil {
		t.Fatalf("空歌名应返回 nil：%v", got)
	}
	if got := TrackMatchCandidates(Obj{}, "", []string{"第一首"}, 3, 12, 8, nil); got != nil {
		t.Fatalf("空歌手应返回 nil：%v", got)
	}
}

func TestVersionFit(t *testing.T) {
	smeta := []interface{}{
		Obj{"id": "s1", "name": "第一首", "duration": 200.0},
		Obj{"id": "s2", "name": "第二首", "duration": 210.0},
		Obj{"id": "s3", "name": "第三首", "duration": 220.0},
	}
	meta := Obj{"songs": []interface{}{"第一首", "第二首", "第三首"}, "songs_meta": smeta}
	tracks := []Obj{
		{"id": "t2", "track_no": "02", "title": "第二首", "duration": 210.0},
		{"id": "t1", "track_no": "01", "title": "第一首", "duration": 200.0},
		{"id": "t3", "track_no": "03", "title": "第三首", "duration": 220.0},
	}

	res := VersionFit(tracks, meta, 0, 0)
	if res["kind"] != "exact" {
		t.Fatalf("曲目数与时长都对得上应为 exact：%v", res)
	}
	if res["order_ok"] != true || res["dur_ok"] != true || res["mapped"] != 3 || res["extra"] != 0 {
		t.Fatalf("exact 判定字段错误：%v", res)
	}
	if r := core.NumOr(res["ratio"], 0); r != 1.0 {
		t.Fatalf("ratio=%v", r)
	}

	// 时长差 30 秒 → 超过默认 3 秒容差，kind 变 dur
	bad := []Obj{
		{"id": "t2", "track_no": "02", "title": "第二首", "duration": 210.0},
		{"id": "t1", "track_no": "01", "title": "第一首", "duration": 230.0},
		{"id": "t3", "track_no": "03", "title": "第三首", "duration": 220.0},
	}
	res = VersionFit(bad, meta, 0, 0)
	if res["kind"] != "dur" || res["dur_ok"] != false {
		t.Fatalf("时长超差应为 dur：%v", res)
	}
	if list, _ := res["dur_bad"].([]interface{}); len(list) != 1 {
		t.Fatalf("应报 1 首时长不符：%v", res["dur_bad"])
	}
	// 容差放宽到 40 秒后重新判定 exact
	if res = VersionFit(bad, meta, 40, 0.5); res["kind"] != "exact" {
		t.Fatalf("放宽容差后应回到 exact：%v", res)
	}

	// 本地少一首 → 平台多，prefix 完整 → subset
	res = VersionFit(tracks[:2], meta, 0, 0)
	if res["kind"] != "subset" {
		t.Fatalf("本地少一首应为 subset：%v", res)
	}
	if n := int(core.NumOr(res["extra"], -1)); n != 0 {
		t.Fatalf("本地更少时 extra 应为 0：%d", n)
	}

	// 本地多一首 → extra
	res = VersionFit(append(tracks, Obj{"id": "t4", "track_no": "04", "title": "第四首", "duration": 100.0}), meta, 0, 0)
	if res["kind"] != "extra" {
		t.Fatalf("本地多一首应为 extra：%v", res)
	}
	if n := int(core.NumOr(res["extra"], -1)); n != 1 {
		t.Fatalf("extra=%d", n)
	}

	// 空曲目表 / 空歌单 → none
	if res = VersionFit(nil, meta, 0, 0); res["kind"] != "none" || res["remote"] != 3 {
		t.Fatalf("空本地应为 none：%v", res)
	}
	if res = VersionFit(tracks, Obj{}, 0, 0); res["kind"] != "none" || res["local"] != 3 {
		t.Fatalf("空歌单应为 none：%v", res)
	}
}

func TestAlbumVersionsForAPIMissingAlbum(t *testing.T) {
	orig := TrackList
	TrackList = func() []Obj { return []Obj{{"id": "t1", "album_id": "别的专辑"}} }
	defer func() { TrackList = orig }()

	got := AlbumVersionsForAPI(Obj{}, "5001", "目标专辑", "某人", "")
	if got["error"] == nil || core.Str(got["error"]) == "" {
		t.Fatalf("专辑不在曲库应给出原因：%v", got["error"])
	}
	// 不能返回 null：前端直接读 versions.length
	versions, ok := got["versions"].([]interface{})
	if !ok || versions == nil || len(versions) != 0 {
		t.Fatalf("versions 必须是空数组：%v", got["versions"])
	}
	albums, ok := got["artist_albums"].([]interface{})
	if !ok || albums == nil || len(albums) != 0 {
		t.Fatalf("artist_albums 必须是空数组：%v", got["artist_albums"])
	}
	if n := int(core.NumOr(got["local_count"], -1)); n != 0 {
		t.Fatalf("local_count=%d", n)
	}
}

func TestAlbumVersionsForAPI(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	orig := TrackList
	TrackList = func() []Obj {
		return []Obj{
			{"id": "t1", "album_id": "5001", "album_name": "目标专辑", "title": "第一首", "tag_artist": "某人"},
			{"id": "t2", "album_id": "5001", "album_name": "目标专辑", "title": "第二首"},
			{"id": "t3", "album_id": "5001", "album_name": "目标专辑", "title": "第三首"},
		}
	}
	defer func() { TrackList = orig }()

	got := AlbumVersionsForAPI(Obj{}, "5001", "", "", "netease")
	if n := int(core.NumOr(got["local_count"], -1)); n != 3 {
		t.Fatalf("local_count=%d", n)
	}
	if core.Str(got["artist"]) != "某人" {
		t.Fatalf("歌手应取 tag_artist：%v", got["artist"])
	}
	if core.Str(got["query"]) != "目标专辑" {
		t.Fatalf("查询词应取 album_name：%v", got["query"])
	}
	versions, _ := got["versions"].([]interface{})
	if len(versions) != 1 {
		t.Fatalf("应有 1 个版本：%v", got["versions"])
	}
	if core.Str(got["error"]) != "" {
		t.Fatalf("正常路径不应带 error：%v", got["error"])
	}
	titles, _ := got["local_titles"].([]interface{})
	if len(titles) != 3 {
		t.Fatalf("local_titles=%v", got["local_titles"])
	}

	// platforms 写 "qq" 时只允许 QQ，网易云结果要被过滤掉（QQ 侧没有数据 → 无版本）
	onlyQQ := AlbumVersionsForAPI(Obj{}, "5001", "", "", "qq")
	if v, _ := onlyQQ["versions"].([]interface{}); len(v) != 0 {
		t.Fatalf("限定 QQ 时不应出现网易云版本：%v", onlyQQ["versions"])
	}

	// 用户手动查询框里的兜底显示名要先剥掉
	manual := AlbumVersionsForAPI(Obj{}, "5001", "未分类专辑（目标专辑）", "某人", "netease")
	if core.Str(manual["query"]) != "目标专辑" {
		t.Fatalf("兜底前缀未剥离：%v", manual["query"])
	}
}

func TestAlbumDetailForRouting(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	if got := AlbumDetailFor(Obj{}, "网易云", "  "); got != nil {
		t.Fatalf("空 id 应返回 nil：%v", got)
	}
	got := AlbumDetailFor(Obj{}, "网易云", "3001")
	if got == nil || got.Name != "目标专辑" || len(got.Songs) != 3 {
		t.Fatalf("网易云分流失败：%+v", got)
	}
	if got.Year == 0 {
		t.Fatalf("年份应取自详情：%+v", got)
	}
	// 大小写不敏感：来源里带 QQ 就走 QQ 接口（此测试服务器没有 QQ 入口 → nil）
	if got := AlbumDetailFor(Obj{}, "QQ音乐", "abc"); got != nil {
		t.Fatalf("QQ 入口缺失时应返回 nil：%+v", got)
	}
}

// fakeScrapeJob 满足 ScrapeJob 接口，用于在不启动真实任务的前提下驱动标签刮削循环。
type fakeScrapeJob struct {
	cancelled bool
	ticks     []int
	logs      []string
}

func (f *fakeScrapeJob) Cancelled() bool { return f.cancelled }
func (f *fakeScrapeJob) Tick(progress int, msg string) {
	f.ticks = append(f.ticks, progress)
}
func (f *fakeScrapeJob) Logf(level, msg string) { f.logs = append(f.logs, msg) }
func (f *fakeScrapeJob) LogP(level, msg, code string, params core.Obj) {
	f.logs = append(f.logs, msg)
}

func TestScrapeAudioTagsRangeSkips(t *testing.T) {
	origSave := SaveTrackBatch
	SaveTrackBatch = func(recs []Obj, bases []Obj) error { return nil }
	defer func() { SaveTrackBatch = origSave }()

	source := []Obj{
		{"id": "t1", "name": "a.flac", "tag_writable": false},
		{"id": "t2", "name": "b.flac", "tag_writable": true, "album_id": "未知"},
	}
	inScope := func(rec Obj) bool { return core.Str(rec["id"]) != "t1" }

	job := &fakeScrapeJob{}
	tagged, covers, saveFailed, cancelled := ScrapeAudioTagsRange(job, Obj{}, source, inScope, nil, true, 80, 100)
	if tagged != 0 || covers != 0 || saveFailed != 0 || cancelled {
		t.Fatalf("都该跳过：%d/%d/%d/%v", tagged, covers, saveFailed, cancelled)
	}
	if len(job.ticks) != 1 {
		t.Fatalf("只应为范围内的 1 首打进度：%v", job.ticks)
	}
	// 进度必须落在 [from, to] 内，不能倒退
	if job.ticks[0] < 80 || job.ticks[0] > 100 {
		t.Fatalf("进度越界：%v", job.ticks)
	}

	// 取消后立刻返回，并把 cancelled 置真
	cancelJob := &fakeScrapeJob{cancelled: true}
	if _, _, _, c := ScrapeAudioTagsRange(cancelJob, Obj{}, source, func(Obj) bool { return true }, nil, true, 0, 100); !c {
		t.Fatal("任务取消应返回 cancelled")
	}
	if len(cancelJob.ticks) != 0 {
		t.Fatalf("取消后不应再打进度：%v", cancelJob.ticks)
	}
}

func TestQQArtistAlbums(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/smartbox":
			// 同名翻唱：歌手对不上的必须被过滤
			_, _ = w.Write([]byte(`{"code":0,"data":{"song":{"itemlist":[
				{"mid":"s1","id":1,"name":"第一首","singer":"另一个人"},
				{"mid":"s2","id":2,"name":"第一首","singer":"某人"}
			]}}}`))
		case "/singlesong":
			_, _ = w.Write([]byte(`{"code":0,"data":[{"album":{"mid":"al1","name":"目标专辑"},
				"singer":[{"mid":"sm1","name":"某人"}],"interval":200}]}`))
		case "/musicu":
			_, _ = w.Write([]byte(`{"code":0,"req_0":{"data":{"total":2,"albumList":[
				{"albumMid":"al1","albumName":"目标专辑","singerName":"某人","totalNum":3,"publishDate":"2006-05-01"},
				{"mid":"al2","name":"另一张","singerName":"某人","totalNum":4,"publicTime":"2011"}
			]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	first := artistAlbumsCached(Obj{}, provider.SourceByLabel(provider.LabelQQ), "某人", 0)
	if len(first) != 2 {
		t.Fatalf("应返回两张专辑：%v", first)
	}
	if first[0].ID != "al1" || first[0].Name != "目标专辑" || first[0].Size != 3 || first[0].Year != 2006 {
		t.Fatalf("第一张字段错误：%+v", first[0])
	}
	// albumMid 空时回落 mid，albumName 空时回落 name，publishDate 空时回落 publicTime
	if first[1].ID != "al2" || first[1].Name != "另一张" || first[1].Year != 2011 {
		t.Fatalf("回落字段错误：%+v", first[1])
	}

	// 第二次走缓存，limit 直接截断
	second := artistAlbumsCached(Obj{}, provider.SourceByLabel(provider.LabelQQ), "某人", 1)
	if len(second) != 1 || second[0].ID != "al1" {
		t.Fatalf("缓存 + limit 截断失败：%v", second)
	}
	if got := artistAlbumsCached(Obj{}, provider.SourceByLabel(provider.LabelQQ), "", 5); got != nil {
		t.Fatalf("空歌手应返回 nil：%v", got)
	}
}

func TestAlbumCoverBytes(t *testing.T) {
	if got := albumCoverBytes(Obj{}, Obj{}, ""); got != nil {
		t.Fatalf("没有任何来源时应返回 nil：%d 字节", len(got))
	}
	dir := t.TempDir()
	cover := []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4}
	if err := os.WriteFile(filepath.Join(dir, "cover.jpg"), cover, 0o600); err != nil {
		t.Fatalf("写封面失败：%v", err)
	}
	got := albumCoverBytes(Obj{}, Obj{}, dir)
	if len(got) != len(cover) {
		t.Fatalf("应回落到专辑目录封面：%d 字节", len(got))
	}
	// 目录里没有封面 → nil
	if got := albumCoverBytes(Obj{}, Obj{}, t.TempDir()); got != nil {
		t.Fatalf("无封面目录应返回 nil：%v", got)
	}
}

// setupTempDataDir 把 store 的数据目录换到临时目录：ResolveAlbumsEx 末尾要整库落盘，
// 不能写进开发机真实曲库，也不能因为写不进去而把「保存失败」当成正常路径。
func setupTempDataDir(t *testing.T) {
	t.Helper()
	t.Setenv(envkeys.TrimPkgVar, t.TempDir())
	store.InitPathsForTest()
	store.ResetRepo()
	store.ResetDBForTest()
	t.Cleanup(func() {
		store.ResetRepo()
		store.ResetDBForTest()
	})
}

func TestResolveAlbumsExAndResolveAlbums(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)
	setupTempDataDir(t)

	origTracks := TrackList
	TrackList = func() []Obj {
		return []Obj{
			{"id": "t1", "album_id": "6001", "album_name": "目标专辑", "tag_artist": "某人", "title": "第一首"},
			{"id": "t2", "album_id": "6001", "album_name": "目标专辑", "title": "第二首"},
			{"id": "t3", "album_id": "6001", "album_name": "目标专辑", "title": "第三首"},
			{"id": "t4", "album_id": "6002", "album_name": "另一张", "tag_artist": "另一个人", "title": "别的"},
		}
	}
	defer func() { TrackList = origTracks }()

	var progress [][2]int
	var matched []string
	items, failed, _ := ResolveAlbumsEx(Obj{}, []string{"6001"}, false,
		func(done, total int) { progress = append(progress, [2]int{done, total}) },
		nil,
		func(albumID string, meta Obj) { matched = append(matched, albumID) })
	if len(failed) != 0 {
		t.Fatalf("6001 应匹配成功：%v", failed)
	}
	if core.Str(items["6001"]) != "目标专辑" {
		t.Fatalf("匹配名 = %v", items["6001"])
	}
	if len(matched) != 1 || matched[0] != "6001" {
		t.Fatalf("onMatched 应回调一次：%v", matched)
	}
	if len(progress) != 1 || progress[0][1] != 1 {
		t.Fatalf("onProgress 应只报 1 张：%v", progress)
	}
	// 结果已经落盘：再读一次库应能看到状态
	saved, _ := LoadAlbumMeta()["6001"].(Obj)
	if saved == nil || core.Str(saved["name"]) != "目标专辑" {
		t.Fatalf("匹配结果未落盘：%v", LoadAlbumMeta())
	}

	// 已解析过的专辑在 force=false 时直接复用，不再请求平台
	items, failed, _ = ResolveAlbumsEx(Obj{}, []string{"6001"}, false, nil, nil, nil)
	if len(failed) != 0 || core.Str(items["6001"]) != "目标专辑" {
		t.Fatalf("复用已解析结果失败：%v %v", items, failed)
	}

	// 取消：第一张之前就返回，已成功的部分仍保留
	items, _, _ = ResolveAlbumsEx(Obj{}, []string{"6001", "6002"}, false, nil,
		func() bool { return true }, nil)
	if len(items) != 0 {
		t.Fatalf("取消后不应再解析：%v", items)
	}

	// ResolveAlbums 是同步薄封装，6002 平台没有对应专辑 → failed
	got, failed := ResolveAlbums(Obj{}, []string{"6002"}, true)
	if len(failed) != 1 {
		t.Fatalf("6002 应失败：%v %v", got, failed)
	}
	if msg := core.Str(failed["6002"]); !strings.Contains(msg, "平台未找到匹配专辑") {
		t.Fatalf("失败原因应为未找到：%v", msg)
	}
}

func TestCandidatesPayloadMissingTrack(t *testing.T) {
	orig := TrackByID
	TrackByID = func(id string) Obj { return nil }
	defer func() { TrackByID = orig }()

	if _, err := CandidatesPayload(Obj{}, Obj{"track_id": "不存在"}); err == nil {
		t.Fatal("曲目不存在应返回错误")
	}
}

func TestScrapeAudioTagsForWrapper(t *testing.T) {
	// 空来源：什么都不做，也不应 panic
	if tagged, covers, saveFailed, cancelled := ScrapeAudioTagsFor(nil, Obj{}, nil, func(Obj) bool { return true }, nil, true); tagged != 0 ||
		covers != 0 || saveFailed != 0 || cancelled {
		t.Fatalf("空来源应全部为 0：%d/%d/%d/%v", tagged, covers, saveFailed, cancelled)
	}
}
