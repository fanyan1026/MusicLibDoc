package match

// PickLyric 的「平台曲目表直取」分支过去一直没被覆盖：现有用例只测了
// 「拿不到正文 → 返回 nil」这一条，真正决定下载成败的四条分档
// （album_perfect / direct / direct_lowcov / 串烧拒绝）全靠人工点。
// 这里把网易云入口临时指到本地假服务，逐条断言返回值与日志级别。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// withNeteaseLyric 把网易云域名列表换成只返回指定歌词的本地服务。
func withNeteaseLyric(t *testing.T, lrc string, status int) func() int {
	t.Helper()
	hits := 0
	queries := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		queries = append(queries, r.URL.RawQuery)
		if !strings.HasSuffix(r.URL.Path, "/api/song/lyric") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		body := `{"lrc":{"lyric":` + quoteJSON(lrc) + `},"tlyric":{"lyric":""}}`
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	orig := provider.NeteaseHosts
	provider.NeteaseHosts = []string{srv.URL}
	t.Cleanup(func() { provider.NeteaseHosts = orig })
	return func() int { return hits }
}

func quoteJSON(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

// lyricSpans 造一份时间轴铺满 [start, end] 的歌词，末尾留 lastGap 秒空白。
func lyricSpans(start, end float64) string {
	lines := []string{}
	step := (end - start) / 9
	for i := 0; i < 10; i++ {
		lines = append(lines, lrcLine(start+float64(i)*step, "第"+itoa(i+1)+"句"))
	}
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

func lrcLine(sec float64, text string) string {
	mm := int(sec) / 60
	ss := sec - float64(mm)*60
	whole := int(ss)
	frac := int((ss - float64(whole)) * 100)
	return "[" + pad2(mm) + ":" + pad2(whole) + "." + pad2(frac) + "]" + text
}

func pad2(v int) string {
	if v < 10 {
		return "0" + itoa(v)
	}
	return itoa(v)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	out := ""
	for v > 0 {
		out = string(rune('0'+v%10)) + out
		v /= 10
	}
	return out
}

func directSlot(duration float64) *Slot {
	return &Slot{SongID: "9001", Title: "歌", No: 1, Duration: duration}
}

func directTrack(duration float64) model.Track {
	return model.Track{ID: "t1", AlbumID: "a1", Name: "歌", Duration: duration}
}

func directMeta(source string) map[string]model.Album {
	return map[string]model.Album{"a1": {Source: source}}
}

// trusted=true 且时间轴铺满：按 album_perfect 直取，95 分，不再看匹配度。
func TestPickLyricDirectAlbumPerfect(t *testing.T) {
	withNeteaseLyric(t, lyricSpans(1, 180), 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, true)
	if res == nil || res.How != "album_perfect" || res.Score != 95 {
		t.Fatalf("应走 album_perfect/95 分：%#v", res)
	}
	if res.Text == "" || !res.Quality.Sync {
		t.Fatalf("正文与时间轴都要带上：%#v", res)
	}
	if len(*lines) != 1 || !strings.HasPrefix((*lines)[0], "info|") {
		t.Fatalf("album_perfect 应是 info 级日志：%v", *lines)
	}
}

// 未 trusted 时同一份歌词走 direct：分数仍是 95，但要说明「按曲目表直取」。
func TestPickLyricDirectNormal(t *testing.T) {
	withNeteaseLyric(t, lyricSpans(1, 180), 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, false)
	if res == nil || res.How != "direct" || res.Score != 95 {
		t.Fatalf("应走 direct/95 分：%#v", res)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "曲目表直取") {
		t.Fatalf("应说明按曲目表直取：%v", *lines)
	}
}

// 末行远超本地时长（串烧/错版本）必须拒绝：这种情况覆盖率反而最高，
// 一旦放过去就是「歌词整体错位」的最坏结果。
func TestPickLyricDirectRejectsMedley(t *testing.T) {
	withNeteaseLyric(t, lyricSpans(1, 400), 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, false)
	if res != nil {
		t.Fatalf("串烧歌词不应被采用：%#v", res)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "远超本地音频") {
		t.Fatalf("应记录「远超本地音频」的 warn：%v", *lines)
	}
}

// 有时间轴但覆盖偏低：保留直取并标 90 分待确认，不按歌名换源。
func TestPickLyricDirectLowCoverage(t *testing.T) {
	withNeteaseLyric(t, lyricSpans(1, 60), 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, false)
	if res == nil || res.How != "direct_lowcov" || res.Score != 90 {
		t.Fatalf("应走 direct_lowcov/90 分：%#v", res)
	}
	if !strings.Contains((*lines)[0], "覆盖偏低") {
		t.Fatalf("应说明覆盖偏低：%v", *lines)
	}
}

// 4 行短曲没有本地/槽位时长时不能被「行数过少/覆盖过低」误拒。
func TestPickLyricDirectAcceptsShortSongWithoutDuration(t *testing.T) {
	lrc := lrcLine(1, "第一句") + "\n" + lrcLine(6, "第二句") + "\n" +
		lrcLine(11, "第三句") + "\n" + lrcLine(16, "第四句")
	withNeteaseLyric(t, lrc, 0)
	logf, _ := captureLog()
	res := PickLyric(directTrack(0), testRuntime(nil), directSlot(0), directMeta("网易云"), logf, 0, 0, false)
	if res == nil || res.How != "direct_lowcov" || res.Score != 90 {
		t.Fatalf("4 行短曲应走 direct_lowcov/90 分：%#v", res)
	}
}

// 只有一两行的占位/残留时间轴仍不能按 90 分直取。
func TestPickLyricDirectRejectsPlaceholderLines(t *testing.T) {
	withNeteaseLyric(t, lrcLine(1, "第一句")+"\n"+lrcLine(20, "第二句"), 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(0), testRuntime(nil), directSlot(0), directMeta("网易云"), logf, 0, 0, false)
	if res != nil {
		t.Fatalf("一两行占位歌词不应被采用：%#v", res)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "行数过少") {
		t.Fatalf("应记录行数过少的 warn：%v", *lines)
	}
}

// 纯文本歌词（没有时间轴）不能当合格结果，也不能悄悄退化成按歌名搜索。
func TestPickLyricDirectNoTimeline(t *testing.T) {
	withNeteaseLyric(t, "第一句\n第二句\n第三句", 0)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, false)
	if res != nil {
		t.Fatalf("没有时间轴时不应返回候选：%#v", res)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "没有可用时间轴") {
		t.Fatalf("应记录「没有可用时间轴」：%v", *lines)
	}
}

// 平台侧报错必须返回 direct_error 并把原因带出去（调用方据此重试），
// 不能当成「平台没有这份歌词」静默返回 nil。
func TestPickLyricDirectError(t *testing.T) {
	withNeteaseLyric(t, "", http.StatusInternalServerError)
	logf, lines := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), directMeta("网易云"), logf, 0, 0, false)
	if res == nil || res.How != "direct_error" || res.Err == nil {
		t.Fatalf("网络失败应走 direct_error 并带 Err：%#v", res)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "网络/风控") {
		t.Fatalf("应提示可重试的网络/风控失败：%v", *lines)
	}
}

// albumMeta 里没有 source 时回落「网易云」，且 id 用的是槽位 song_id。
func TestPickLyricDirectDefaultsSource(t *testing.T) {
	hits := withNeteaseLyric(t, lyricSpans(1, 180), 0)
	logf, _ := captureLog()
	res := PickLyric(directTrack(200), testRuntime(nil), directSlot(200), map[string]model.Album{}, logf, 0, 0, true)
	if res == nil || res.How != "album_perfect" || res.Cand.Source != "网易云" {
		t.Fatalf("缺 source 应回落网易云：%#v", res)
	}
	if hits() != 1 {
		t.Fatalf("lv=1 命中后不应再试 lv=3，实际请求 %d 次", hits())
	}
}
