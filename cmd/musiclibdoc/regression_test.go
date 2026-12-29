package main

import (
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVerifyLyricLinesKeepsBody(t *testing.T) {
	text := "[ti:测试]\n[ar:歌手]\n[00:01.00]第一句\n[00:05.00]第二句"
	if got := len(jobs.VerifyLyricLines(text)); got != 2 {
		t.Fatalf("带时间轴的真歌词应识别出 2 行，实际 %d 行", got)
	}
	if got := len(jobs.VerifyLyricLines("[00:00.00]纯音乐，请欣赏")); got != 0 {
		t.Fatalf("纯音乐占位不应算歌词，实际 %d 行", got)
	}
}

func TestZhPrefixSetConcurrent(t *testing.T) {
	d := core.LoadZH()
	locales := []string{"cn", "tw", "hk", "sg"}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			d.PrefixSet(locales[i%len(locales)])
		}(i)
	}
	wg.Wait()
}

func TestCombinedFinalScoreNotCompressed(t *testing.T) {
	if got := core.CombinedFinalScore(70, 70, 0, 0); got < 69.9 || got > 70.1 {
		t.Fatalf("两个 70 分候选综合分应约 70，实际 %.2f", got)
	}
	c := core.Candidate{Score: 70, Source: "netease"}
	q := core.Quality{Score: 70}
	if got := core.CombinedScore(c, q); got < 69.9 {
		t.Fatalf("combinedScore 不应被 0.85 权重压缩，实际 %.2f", got)
	}
}

func TestSanitizeConfigPatchBlocksSensitiveFields(t *testing.T) {
	dir := t.TempDir()
	patch := store.SanitizeConfigPatch(map[string]any{
		"access_token_hash": "evil",
		"username":          "evil",
		"music_dirs":        []interface{}{dir, "/"},
		"min_match_score":   float64(120),
		"existing_compare":  "always",
	})
	if _, ok := patch["access_token_hash"]; ok {
		t.Fatalf("不允许覆盖口令哈希")
	}
	if _, ok := patch["username"]; ok {
		t.Fatalf("不允许覆盖用户名")
	}
	dirs := core.ParseStringList(patch["music_dirs"])
	if len(dirs) != 1 || filepath.Clean(dirs[0]) != filepath.Clean(dir) {
		t.Fatalf("音乐目录应只保留合法目录，实际 %v", dirs)
	}
	if n := int(core.NumOr(patch["min_match_score"], 0)); n != 100 {
		t.Fatalf("阈值应被夹到 100，实际 %d", n)
	}
}

func TestValidMusicDirRejectsRootAndMissing(t *testing.T) {
	if store.ValidMusicDir(string(os.PathSeparator)) {
		t.Fatalf("根目录不能作为音乐目录")
	}
	if store.ValidMusicDir(filepath.Join(t.TempDir(), "missing")) {
		t.Fatalf("不存在的目录不能作为音乐目录")
	}
}

func TestScanCancelDoesNotDeadlock(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		p := filepath.Join(dir, "track"+string(rune('a'+i))+".mp3")
		if err := os.WriteFile(p, []byte{}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stop int32
	done := make(chan scan.ScanResult, 1)
	go func() {
		done <- scan.ScanLibrary(map[string]any{"music_dirs": []interface{}{dir}}, nil, true,
			func(int, int, scan.Progress) { atomic.StoreInt32(&stop, 1) },
			func() bool { return atomic.LoadInt32(&stop) == 1 })
	}()
	select {
	case res := <-done:
		if !res.Stopped {
			t.Fatal("扫描中途取消后必须返回 Stopped=true")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("取消后扫描没有返回，结果通道疑似未关闭")
	}
}

func id3v23(body []byte) []byte {
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((len(body) >> 21) & 0x7f),
		byte((len(body) >> 14) & 0x7f),
		byte((len(body) >> 7) & 0x7f),
		byte(len(body) & 0x7f)}
	// 末尾补合法 MPEG 帧头：ReadMP3/写入回读会校验容器，纯 ID3 夹具不再算 MP3。
	return append(append(hdr, body...), 0xFF, 0xFB, 0x90, 0x64, 0, 0)
}

func TestRewriteMP3KeepsTXXXLyricUnlessDropping(t *testing.T) {
	p := filepath.Join(t.TempDir(), "txxx.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "测试曲"), media.TXXXFrame("LYRICS", "第一句\n第二句")...)
	if err := os.WriteFile(p, id3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// 普通修演唱者：不该顺手把 TXXX 歌词删掉。
	if err := media.WriteAudioTags(p, map[string]string{"artist": "新歌手"}, nil, false); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mp3Text["LYRICS"] == "" {
		t.Fatalf("只改演唱者时 TXXX 歌词被误删")
	}
	// 明确要求丢弃歌词时才允许删。
	if err := media.WriteAudioTags(p, map[string]string{"artist": "新歌手"}, nil, true); err != nil {
		t.Fatal(err)
	}
	info, err = media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mp3Text["LYRICS"] != "" {
		t.Fatalf("dropLyric=true 时 TXXX 歌词仍被保留")
	}
}

func TestProviderClientCacheAndProxyDial(t *testing.T) {
	cfg := map[string]any{"net": map[string]any{"prefer_ipv4": true, "proxy": ""}}
	c1 := provider.ProviderClient(testRuntime(cfg))
	c2 := provider.ProviderClient(testRuntime(cfg))
	if c1 != c2 {
		t.Fatalf("相同网络配置没有复用 http.Client")
	}
	cfg2 := map[string]any{"net": map[string]any{"prefer_ipv4": true, "proxy": "http://127.0.0.1:7890"}}
	c3 := provider.ProviderClient(testRuntime(cfg2))
	if c3 == c1 {
		t.Fatalf("换了代理仍复用了旧 http.Client")
	}
	// 走代理时不能强制 tcp4，否则仅 IPv6 的代理地址会连不上。
	tr := provider.ProviderTransport(true, &url.URL{Scheme: "http", Host: "[::1]:7890"})
	if tr.DialContext != nil && reflect.ValueOf(tr.DialContext).Pointer() == reflect.ValueOf(provider.DialIPv4Ref()).Pointer() {
		t.Fatalf("代理配置下仍把 DialContext 强制为 tcp4")
	}
}

type closeTrackingTransport struct {
	closed int32
}

func (t *closeTrackingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("测试 Transport 不应真正发出请求")
}

func (t *closeTrackingTransport) CloseIdleConnections() {
	atomic.AddInt32(&t.closed, 1)
}

func providerClientKey(port int) string {
	u, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	return fmt.Sprintf("true|%s|%s", u.String(), 12*time.Second)
}

func TestProviderClientCacheBounded(t *testing.T) {
	provider.ResetClientCache()

	cfg := func(port int) map[string]any {
		return map[string]any{"net": map[string]any{"prefer_ipv4": true,
			"proxy": fmt.Sprintf("http://127.0.0.1:%d", port)}}
	}

	// 同一个代理写不写末尾斜杠应命中同一个缓存槽。
	cA := provider.ProviderClient(testRuntime(cfg(7900)))
	cB := provider.ProviderClient(testRuntime(map[string]any{"net": map[string]any{"prefer_ipv4": true, "proxy": "http://127.0.0.1:7900/"}}))
	if cA != cB {
		t.Fatalf("同一代理的两种写法没有复用 http.Client")
	}

	bKey := providerClientKey(7901)
	provider.ProviderClient(testRuntime(cfg(7901)))
	// 访问一次 A，把它移到 LRU 末尾；此时 B 才应该是最久未使用。
	provider.ProviderClient(testRuntime(cfg(7900)))
	for i := 2; i <= 7; i++ {
		provider.ProviderClient(testRuntime(cfg(7900 + i)))
	}

	if got := provider.ClientCacheLen(); got != provider.ClientCacheMax {
		t.Fatalf("缓存没有填满：%d", got)
	}
	bClient := provider.ClientCacheGet(bKey)
	if bClient == nil {
		t.Fatalf("LRU 测试前 B 已缺失")
	}
	tracker := &closeTrackingTransport{}
	bClient.Transport = tracker

	// 再创建第 9 个，应该淘汰最久未使用的 B，而不是刚访问过的 A。
	provider.ProviderClient(testRuntime(cfg(7908)))

	n := provider.ClientCacheLen()
	aThere := provider.ClientCacheGet(providerClientKey(7900)) != nil
	bThere := provider.ClientCacheGet(bKey) != nil
	if n > provider.ClientCacheMax {
		t.Fatalf("缓存超过上限：%d", n)
	}
	if bThere {
		t.Fatalf("最久未使用的 Client 没有被淘汰")
	}
	if !aThere {
		t.Fatalf("刚访问过的 Client 被误淘汰，LRU 逻辑不对")
	}
	if got := atomic.LoadInt32(&tracker.closed); got != 1 {
		t.Fatalf("被淘汰 Client 没有 CloseIdleConnections，调用次数 %d", got)
	}
}

func TestScanWalkErrorMarksRootBadAndDropsPartialFiles(t *testing.T) {
	root := t.TempDir()
	audio := filepath.Join(root, "track.mp3")
	if err := os.WriteFile(audio, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	oldWalk := scan.WalkFiles
	scan.WalkFiles = func(_ string, fn filepath.WalkFunc) error {
		if err := fn(audio, info, nil); err != nil {
			return err
		}
		return errors.New("injected walk failure")
	}
	defer func() { scan.WalkFiles = oldWalk }()

	res := scan.ScanLibrary(map[string]any{"music_dirs": []interface{}{root}}, nil, true, nil, nil)
	if len(res.BadRoots) != 1 || res.BadRoots[0] != root {
		t.Fatalf("Walk 错误应标记 BadRoots，实际 %v", res.BadRoots)
	}
	if len(res.Tracks) != 0 {
		t.Fatalf("失败根目录的部分遍历结果不得提交，实际 %d 首", len(res.Tracks))
	}
}

func reusableScanTrack(path, lrc, bi string) map[string]any {
	return map[string]any{
		"id": scan.TrackID(path), "path": path, "name": filepath.Base(path), "title": "song",
		"lrc_path": lrc, "lrc_name": filepath.Base(lrc), "rules": scan.RulesVer,
		"sig":    []interface{}{scan.AudioSig(path), scan.LrcSigArr(lrc), scan.RulesVer, bi},
		"issues": []map[string]any{}, "status": "ok", "issue_count": 0,
	}
}

func TestScanResolvedDuplicateRecomputesStatus(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.mp3")
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(audio, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]一\n[00:02.00]二\n[00:03.00]三\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := reusableScanTrack(audio, lrc, "std")
	old["issues"] = []map[string]any{map[string]any{"code": "lrc_wrong", "level": "medium", "extra": map[string]any{"reason": "duplicate"}}}
	old["status"] = "warn"
	old["issue_count"] = 1
	prev := map[string]any{"tracks": map[string]any{scan.TrackID(audio): old}}

	res := scan.ScanLibrary(map[string]any{"music_dirs": []interface{}{dir}}, model.LibraryFromObj(prev), false, nil, nil)
	if len(res.Tracks) != 1 {
		t.Fatalf("应返回一首曲目，实际 %d", len(res.Tracks))
	}
	got := model.TracksToObj(res.Tracks)[0]
	if len(scan.IssueList(got)) != 0 || core.Str(got["status"]) != "ok" || core.NumOr(got["issue_count"], -1) != 0 {
		t.Fatalf("重复问题消失后状态未重算：status=%v count=%v issues=%v", got["status"], got["issue_count"], got["issues"])
	}
}

func TestScanSignatureIncludesBilingualMode(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.mp3")
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(audio, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]first\n[00:02.00]第二\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, scanBi string
		wantReused   bool
	}{{"相同模式复用", "std", true}, {"模式变化重检", "merge", false}} {
		t.Run(tc.name, func(t *testing.T) {
			old := reusableScanTrack(audio, lrc, "std")
			prev := map[string]any{"tracks": map[string]any{scan.TrackID(audio): old}}
			res := scan.ScanLibrary(map[string]any{"music_dirs": []interface{}{dir}, "bi": tc.scanBi}, model.LibraryFromObj(prev), false, nil, nil)
			if len(res.Tracks) != 1 {
				t.Fatalf("应返回一首曲目，实际 %d", len(res.Tracks))
			}
			reused, _ := model.TracksToObj(res.Tracks)[0]["reused"].(bool)
			if reused != tc.wantReused {
				t.Fatalf("reused=%v，期望 %v", reused, tc.wantReused)
			}
		})
	}
}

func TestIsVariousArtistUsesSharedAliases(t *testing.T) {
	for _, name := range []string{"群星", "Various Artists", "Various", "精选集", "multiple artists", "各种艺术家", "众艺人"} {
		if !scan.IsVariousArtist(name) {
			t.Errorf("共享群星别名 %q 未识别", name)
		}
	}
	if scan.IsVariousArtist("周杰伦") {
		t.Fatal("普通歌手不得判为群星")
	}
}
