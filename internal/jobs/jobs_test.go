package jobs

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func newTestJob() *Job {
	return &Job{JobState: jobState{Status:  "queued", Started: time.Now(), Logs:    []model.JobLog{}, Summary: map[string]any{}}, ID:      "j1", Title:   "测试任务", Kind:    "scan"}
}

// 任务结束时必须清掉曲库聚合视图缓存，避免 2 秒版本漂移宽限让收尾刷新读到旧数据。
func TestJobFinishResetsLibraryCache(t *testing.T) {
	old := store.LibraryBuilder
	defer func() { store.LibraryBuilder = old }()
	calls := 0
	store.LibraryBuilder = func() store.LibraryPayload {
		calls++
		return store.LibraryPayload{"calls": calls}
	}
	store.LibraryCache().Reset()
	_ = store.LibraryCache().Get()
	if calls != 1 {
		t.Fatalf("首次构建应调用 builder 1 次，实际 %d", calls)
	}
	j := &Job{JobState: jobState{Status: "done", Started: time.Now(), Logs: []model.JobLog{}, Summary: model.NoteParams{}}, ID: "finish-cache", Kind: "fix"}
	j.SuppressNotify = true
	NewManager().finish(j)
	_ = store.LibraryCache().Get()
	if calls != 2 {
		t.Fatalf("任务结束后曲库缓存应立即失效，builder 应再调用一次，实际 %d", calls)
	}
}

// 扫描快照里的 full 必须来自真实启动入口：只给 Job 手工塞 Request 的测试会绕开
// 构造函数，掩盖「真入口从不保存 Request、full 永远是 false」的问题。
func TestScanSnapshotExposesFullFlag(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	file := filepath.Join(root, "album", "01 - 晴天.flac")
	writeTestFile(t, file, "not-audio")

	full := Default.StartScan(true, "", "std")
	if full == nil {
		t.Fatal("空闲时应当能启动扫描")
	}
	if snap := full.Snapshot(); snap.Full == nil || !*snap.Full {
		t.Fatalf("全量扫描的快照应带 full=true，实际 %#v", snap.Full)
	}
	waitJobEnd(t, full)
	freeScanSlot(t)
	if snap := full.Snapshot(); snap.Full == nil || !*snap.Full {
		t.Fatalf("任务结束后仍应保留 full=true，实际 %#v", snap.Full)
	}

	inc := Default.StartScan(false, "", "std")
	if inc == nil {
		t.Fatal("空闲时应当能启动增量扫描")
	}
	if snap := inc.Snapshot(); snap.Full == nil || *snap.Full {
		t.Fatalf("增量扫描的快照应带 full=false，实际 %#v", snap.Full)
	}
	waitJobEnd(t, inc)
	freeScanSlot(t)

	// 非扫描任务不应带 full，避免前端误判为可续扫。
	fixJob := &Job{JobState: jobState{Status: "done", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "j3", Kind: "fix", Request: map[string]any{"full": true}}
	if fixJob.Snapshot().Full != nil {
		t.Fatal("非扫描任务不应带 full")
	}
}

// 类型化快照必须保持旧 JSON 协议的字段名、可选字段与空数组形态；
// 特别是 full=false 与 queue_pos=0 不能被 omitempty 吞掉。
func TestJobSnapshotJSONProtocol(t *testing.T) {
	j := newTestJob()
	j.SetStageC("扫描", "正在匹配 3 首歌词", "lyrics_match_start", map[string]any{"n": 3})
	j.SetSummary(map[string]any{"scope": "全部曲目"})
	snap := j.Snapshot()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("序列化快照失败：%v", err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("反序列化快照失败：%v", err)
	}
	for _, k := range []string{
		"id", "title", "kind", "status", "stage", "progress", "total", "elapsed",
		"message", "logs", "summary", "live_items", "events", "event_seq", "log_seq",
		"message_code", "message_params", "queue_pos", "full",
	} {
		if _, ok := body[k]; !ok {
			t.Fatalf("快照缺少协议字段 %s：%s", k, raw)
		}
	}
	if body["full"] != false || body["queue_pos"] != float64(0) {
		t.Fatalf("full=false / queue_pos=0 应保留：%s", raw)
	}
	for _, k := range []string{"logs", "live_items", "events"} {
		if list, ok := body[k].([]interface{}); !ok || len(list) != 0 {
			t.Fatalf("%s 空数组形态不对：%s", k, raw)
		}
	}
	j.Summary["scope"] = "被改"
	if core.Str(snap.Summary["scope"]) != "全部曲目" {
		t.Fatalf("快照摘要必须深拷贝：%v", snap.Summary)
	}

	plain := (&Job{JobState: jobState{Status: "done", Started: time.Now(), Logs: []model.JobLog{}, Summary: model.NoteParams{}}, ID: "f1", Kind: "fix"}).Snapshot()
	raw, err = json.Marshal(plain)
	if err != nil {
		t.Fatalf("序列化普通任务失败：%v", err)
	}
	body = nil
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("反序列化普通任务失败：%v", err)
	}
	for _, k := range []string{"queue_pos", "full", "message_params", "title_params"} {
		if _, ok := body[k]; ok {
			t.Fatalf("非队列/扫描任务不应带 %s：%s", k, raw)
		}
	}
}

func TestJobProgressSnapshot(t *testing.T) {
	j := newTestJob()
	j.SetTotal(10)
	j.Tick(4, "处理中")
	j.SetStage("scan", "扫描目录")
	snap := j.Snapshot()
	if snap.Total != 10 || snap.Progress != 4 {
		t.Fatalf("进度快照不对：%#v", snap)
	}
	if snap.Stage != "scan" || snap.Message != "扫描目录" {
		t.Fatalf("阶段/消息不对：%#v", snap)
	}
	if snap.QueuePos == nil {
		t.Fatal("queued 任务快照应带 queue_pos")
	}
	if j.GetStatus() != "queued" {
		t.Fatalf("状态=%q", j.GetStatus())
	}
}

// TickC 要同时写中文进度和稳定 message code；Tick / SetStage 必须把上一轮
// 的 code 清掉，否则前端会拿旧模板翻译新的纯数据进度。
func TestJobTickCarriesMessageCode(t *testing.T) {
	j := newTestJob()
	j.TickC(3, "正在匹配平台专辑（3/10）", "lyrics_album_match_progress",
		map[string]any{"done": 3, "total": 10})
	snap := j.Snapshot()
	if snap.MessageCode != "lyrics_album_match_progress" {
		t.Fatalf("TickC 未带 message_code：%#v", snap)
	}
	if int(core.NumOr(snap.MessageParams["done"], 0)) != 3 {
		t.Fatalf("TickC 未带参数：%#v", snap)
	}
	j.Tick(4, "下一首.flac")
	snap = j.Snapshot()
	if snap.MessageCode != "" || snap.MessageParams != nil {
		t.Fatalf("Tick 应清掉上一轮的 message_code：%#v", snap)
	}
}

// 动态任务标题要带稳定标题码，前端才能把「自动刮削（N 首）」翻成英文。
func TestJobTitleCodeSnapshot(t *testing.T) {
	j := newJobC("自动刮削（3 首）", "auto", "auto_scrape_job", map[string]any{"n": 3})
	snap := j.Snapshot()
	if snap.Title != "自动刮削（3 首）" {
		t.Fatalf("中文兜底标题丢了：%#v", snap)
	}
	if snap.TitleCode != "auto_scrape_job" {
		t.Fatalf("title_code 未进快照：%#v", snap)
	}
	if int(core.NumOr(snap.TitleParams["n"], 0)) != 3 {
		t.Fatalf("title_params 未进快照：%#v", snap)
	}

	// 没有标题码的静态标题不应凭空多出字段，前端继续按中文原文查表。
	plain := newTestJob().Snapshot()
	if plain.TitleCode != "" || plain.TitleParams != nil {
		t.Fatalf("静态标题不应带 title_code：%#v", plain)
	}
}

// 扫描进度带 code 的走 TickC；逐文件进度只有文件名，必须回退到 Tick，
// 否则前端会拿「已发现 N 个音频」的模板去翻译文件名。
func TestTickScanProgressRouting(t *testing.T) {
	j := newTestJob()
	tickScanProgress(j, 0, scan.Progress{
		Text: "已发现 2 个音频 / 1 个歌词", Code: "scan_discovered",
		Params: map[string]any{"n": 2, "lrc": 1},
	})
	snap := j.Snapshot()
	if snap.MessageCode != "scan_discovered" {
		t.Fatalf("带 code 的进度未走 TickC：%#v", snap)
	}
	if int(core.NumOr(snap.MessageParams["lrc"], 0)) != 1 {
		t.Fatalf("进度参数丢失：%#v", snap)
	}

	tickScanProgress(j, 1, scan.Progress{Text: "周杰伦 - 晴天.flac"})
	snap = j.Snapshot()
	if snap.Message != "周杰伦 - 晴天.flac" {
		t.Fatalf("逐文件进度文案不对：%#v", snap)
	}
	if snap.MessageCode != "" {
		t.Fatalf("逐文件进度应清掉 message_code：%#v", snap)
	}
}

func TestJobCancelAndAbort(t *testing.T) {
	j := newTestJob()
	if !j.RequestCancel() {
		t.Fatal("queued 任务应可取消")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("排队任务取消后状态=%q", j.GetStatus())
	}
	if !j.Cancelled() {
		t.Fatal("取消标记未生效")
	}
	if j.RequestCancel() {
		t.Fatal("已取消任务不应再次取消")
	}

	done := &Job{JobState: jobState{Status: "done", Started: time.Now()}}
	if done.RequestCancel() {
		t.Fatal("已完成任务不应可取消")
	}
}

func TestEmptyScanBlocked(t *testing.T) {
	if !emptyScanBlocked(0, 10) {
		t.Fatal("新扫描 0 首、旧库非空时应阻断")
	}
	if emptyScanBlocked(5, 10) || emptyScanBlocked(0, 0) {
		t.Fatal("非空结果或空库不应阻断")
	}
}

func TestMergeWatchOrphans(t *testing.T) {
	root := filepath.Join("vol", "music")
	out := mergeWatchOrphansSkip(
		[]string{filepath.Join(root, "keep"), filepath.Join("other", "orphan")},
		[]string{filepath.Join(root, "new"), filepath.Join(root, "new")},
		[]string{root},
		nil)
	want := []string{
		filepath.Join("other", "orphan"),
		filepath.Join(root, "new"),
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("合并结果=%v，应为 %v", out, want)
	}
}

func TestInAnyRootAndWatchRemovalRoots(t *testing.T) {
	root := filepath.Join("vol", "music")
	if !inAnyRoot(root, []string{root}) {
		t.Fatal("根目录自身应算在范围内")
	}
	if !inAnyRoot(filepath.Join(root, "a", "b.flac"), []string{root}) {
		t.Fatal("子路径应算在范围内")
	}
	if inAnyRoot(filepath.Join("vol", "music2", "a"), []string{root}) {
		t.Fatal("同前缀的兄弟目录不应算在范围内")
	}
	if inAnyRoot("", []string{root}) {
		t.Fatal("空路径不应算在范围内")
	}

	roots := []string{root, filepath.Join("vol", "music2")}
	got := watchRemovalRoots(roots, []string{root})
	if len(got) != 1 || got[0] != roots[1] {
		t.Fatalf("删除判定范围=%v", got)
	}
	if got := watchRemovalRoots(roots, nil); len(got) != 2 {
		t.Fatalf("无坏目录时应原样返回：%v", got)
	}
}

func TestVerifyHelpers(t *testing.T) {
	if got := verifyNormBody("Hello, 世界！ 123"); got != "hello世界123" {
		t.Fatalf("verifyNormBody=%q", got)
	}
	if core.VerifySongKey("Hello") == "" {
		t.Fatal("歌名 key 不应为空")
	}
	if got := verifyBodyText("[00:01.00]第一句\n[00:03.00]第二句"); got != "第一句\n第二句" {
		t.Fatalf("verifyBodyText=%q", got)
	}
	lines := VerifyLyricLines("[00:01.00]第一句\n[00:03.00]第二句")
	if len(lines) != 2 {
		t.Fatalf("歌词行=%v", lines)
	}
	// 致谢行只在前面已有至少 3 行正文时才过滤；短歌末尾的“谢谢”是真实歌词。
	if got := VerifyLyricLines("[00:01.00]第一句\n[00:03.00]谢谢收听"); len(got) != 2 || got[1] != "谢谢收听" {
		t.Fatalf("不足 3 行正文时结尾致谢应保留：%v", got)
	}
	if got := VerifyLyricLines("[00:01.00]第一句\n[00:03.00]第二句\n[00:05.00]谢谢收听"); len(got) != 3 {
		t.Fatalf("2 行正文后的谢谢不应截掉：%v", got)
	}
	if got := VerifyLyricLines("[00:01.00]第一句\n[00:03.00]第二句\n[00:05.00]第三句\n[00:07.00]谢谢收听"); len(got) != 3 || got[2] != "第三句" {
		t.Fatalf("3 行正文后的结尾致谢应被过滤：%v", got)
	}
	if got := VerifyLyricLines("[00:01.00]谢谢"); len(got) != 1 || got[0] != "谢谢" {
		t.Fatalf("整首只有致谢词时应保留：%v", got)
	}
	// 短样本：1 句时包含率再高也封顶 0.5；2 句至少命中 2 个不同 bigram 才放行。
	if got := shortSampleSimilarity("[00:01.00]我爱你", "[00:02.00]我爱你\n[00:04.00]别的话", 1); got > 0.5 {
		t.Fatalf("单句短样本相似度应封顶 0.5，实际 %v", got)
	}
	if got := shortSampleSimilarity("[00:01.00]爱你", "[00:02.00]爱你\n[00:04.00]别的话", 2); got > 0.5 {
		t.Fatalf("命中 bigram 不足 2 条的短样本应封顶 0.5，实际 %v", got)
	}
	if got := shortSampleSimilarity("[00:01.00]我爱你的歌\n[00:03.00]旋律在响", "[00:01.00]我爱你的歌\n[00:03.00]旋律在响\n[00:05.00]第三句", 2); got < 0.99 {
		t.Fatalf("两句命中多个 bigram 的短样本应保留包含率，实际 %v", got)
	}
	if got := VerifyLyricLines("[00:01.00]第一句\n[00:02.00]谢谢\n[00:03.00]第二句"); len(got) != 3 {
		t.Fatalf("正文中的谢谢不应被当噪声删掉：%v", got)
	}
	// 短样本片段匹配最高只能给建议人工确认，不能返回 ok。
	if r := verifyVerdict("id", "歌名", 0.8, "netease", "歌名", true, 1, 0.30, 0.55); r.Status != "warn" || !strings.HasPrefix(r.Detail, "建议人工确认：") {
		t.Fatalf("短样本高包含率应为 warn：%+v", r)
	}
	if r := verifyVerdict("id", "歌名", 0.8, "netease", "歌名", false, 5, 0.30, 0.55); r.Status != "ok" {
		t.Fatalf("正常样本高相似度应为 ok：%+v", r)
	}
	if r := verifyVerdict("id", "歌名", 0.2, "netease", "歌名", true, 1, 0.30, 0.55); r.Status != "wrong" {
		t.Fatalf("短样本低包含率应为 wrong：%+v", r)
	}
}

func TestBigramsAndSimilarity(t *testing.T) {
	bg := bigrams("abc")
	if !bg["ab"] || !bg["bc"] || len(bg) != 2 {
		t.Fatalf("bigrams(abc)=%v", bg)
	}
	if bg := bigrams("a"); !bg["a"] {
		t.Fatalf("单字符 bigrams=%v", bg)
	}
	if got := LyricSimilarityPy("abc", "abc"); got != 1.0 {
		t.Fatalf("相同文本相似度=%v", got)
	}
	if got := LyricSimilarityPy("abc", "xyz"); got != 0.0 {
		t.Fatalf("完全不同文本相似度=%v", got)
	}
	// 短文本被长文本完全包含时不能拿到高分：分母不能取较小集合，避免几行重复歌词
	// 把另一首歌的整段歌词判成同一首。
	short := "[00:01.00]我爱你\n[00:02.00]我爱你\n[00:03.00]我爱你\n[00:04.00]我爱你"
	var other strings.Builder
	for i := 0; i < 40; i++ {
		other.WriteString(fmt.Sprintf("[%02d:00.00]这是另一首歌的第%d句完全不同歌词\n", i%59, i))
	}
	long := short + "\n" + other.String()
	if got := LyricSimilarityPy(short, long); got >= 0.2 {
		t.Fatalf("短重复歌词 vs 长歌词相似度应显著下降，实际 %v", got)
	}
	// 单语本地歌词 vs 平台双语（中文原文 + 英文译文）：译文不能把相似度压到
	// 核对阈值 0.55 以下，否则会被误报成疑似错配。
	var localB, biB strings.Builder
	for i := 0; i < 20; i++ {
		line := fmt.Sprintf("这是第%d句中文歌词内容不一样", i)
		fmt.Fprintf(&localB, "[%02d:00.00]%s\n", i, line)
		fmt.Fprintf(&biB, "[%02d:00.00]%s\n[%02d:00.00]This is the English translation of line number %d\n", i, line, i, i)
	}
	if got := LyricSimilarityPy(localB.String(), biB.String()); got < 0.55 {
		t.Fatalf("单语本地 vs 双语平台相似度不应低于 0.55，实际 %v", got)
	}
}

// 韩/泰/俄/日文歌词不能被字符白名单清空，否则核对会误判为错配。
func TestVerifyNonCJKScripts(t *testing.T) {
	localKo := "[00:01.00]첫 번째 한국어 가사\n[00:03.00]두 번째 한국어 가사"
	platKo := localKo + "\n[00:01.00]First line English translation\n[00:03.00]Second line English translation"
	if got := LyricSimilarityPy(localKo, platKo); got < 0.99 {
		t.Fatalf("韩文歌词相似度=%v", got)
	}
	localRu := "[00:01.00]Первая строка песни\n[00:03.00]Вторая строка песни"
	platRu := localRu + "\n[00:01.00]First line English translation\n[00:03.00]Second line English translation"
	if got := LyricSimilarityPy(localRu, platRu); got < 0.99 {
		t.Fatalf("俄文歌词相似度=%v", got)
	}
	localTh := "[00:01.00]เนื้อเพลงภาษาไทยบรรทัดแรก\n[00:03.00]เนื้อเพลงภาษาไทยบรรทัดที่สอง"
	platTh := localTh + "\n[00:01.00]First line English translation\n[00:03.00]Second line English translation"
	if got := LyricSimilarityPy(localTh, platTh); got < 0.99 {
		t.Fatalf("泰文歌词相似度=%v", got)
	}
	localJa := "[00:01.00]今日はいい天気ですね\n[00:03.00]明日も晴れるといいな"
	platJa := localJa + "\n[00:01.00]Nice weather today\n[00:03.00]Hope it is sunny tomorrow too"
	if got := LyricSimilarityPy(localJa, platJa); got < 0.99 {
		t.Fatalf("日文歌词相似度=%v", got)
	}
	localAr := "[00:01.00]هذه كلمات الأغنية الأولى\n[00:03.00]وهذه كلمات الأغنية الثانية"
	platAr := localAr + "\n[00:01.00]This is the English translation of the first line\n[00:03.00]This is the English translation of the second line"
	if got := LyricSimilarityPy(localAr, platAr); got < 0.99 {
		t.Fatalf("阿拉伯文歌词相似度=%v", got)
	}
	localHi := "[00:01.00]यह पहली पंक्ति के बोल है\n[00:03.00]यह दूसरी पंक्ति के बोल है"
	platHi := localHi + "\n[00:01.00]This is the English translation of the first line\n[00:03.00]This is the English translation of the second line"
	if got := LyricSimilarityPy(localHi, platHi); got < 0.99 {
		t.Fatalf("天城文歌词相似度=%v", got)
	}
	localHe := "[00:01.00]אלו מילות השיר הראשונות\n[00:03.00]אלו מילות השיר השניות"
	platHe := localHe + "\n[00:01.00]This is the English translation of the first line\n[00:03.00]This is the English translation of the second line"
	if got := LyricSimilarityPy(localHe, platHe); got < 0.99 {
		t.Fatalf("希伯来文歌词相似度=%v", got)
	}
	if got := verifyNormBody("Привет, мир! 123"); got != "приветмир123" {
		t.Fatalf("verifyNormBody 非拉丁字母=%q", got)
	}
	if lines := VerifyLyricLines("[00:01.00]첫 줄\n[00:02.00]그대의 연주가 시작돼\n작사: 김씨\n작곡: 박씨\n연주"); len(lines) != 2 || lines[0] != "첫 줄" || lines[1] != "그대의 연주가 시작돼" {
		t.Fatalf("韩文制作名单应按行首角色过滤，正文含 연주 不能误删：%v", lines)
	}
}

// 纯文本歌词同样要过滤制作名单，不能把名单混进相似度分母。
func TestPlainTextCreditsExcludedFromSimilarity(t *testing.T) {
	var local, plat strings.Builder
	for i := 0; i < 10; i++ {
		line := fmt.Sprintf("这是第%d句相同的歌词内容", i)
		local.WriteString(line + "\n")
		plat.WriteString(line + "\n")
	}
	local.WriteString("作词：甲\n作曲：乙\n编曲：丙\n")
	plat.WriteString("Lyricist: Someone\nComposer: Someone Else\nArranger: Another\n")
	if got := LyricSimilarityPy(local.String(), plat.String()); got < 0.99 {
		t.Fatalf("纯文本制作名单不应压低相似度，实际 %v", got)
	}
	if lines := VerifyLyricLines(local.String()); len(lines) != 10 {
		t.Fatalf("纯文本应只保留 10 行歌词，实际 %d 行：%v", len(lines), lines)
	}
}

func TestRenamedScopeIDs(t *testing.T) {
	recs := []model.Track{
		{ID: "new1", Extra: map[string]any{"prev_id": "old1"}},
		{ID: "", Extra: map[string]any{"prev_id": "old2"}},
	}
	got := renamedScopeIDs([]string{"old1", "old2", "keep"}, recs)
	want := []string{"new1", "old2", "keep"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("重命名后 ID=%v，应为 %v", got, want)
	}
}

func TestCompletedAutoIDs(t *testing.T) {
	j := &Job{JobState: jobState{Started: time.Now(), Summary: map[string]any{"scope_ids": []interface{}{"a", "b"}}}}
	if got := completedAutoIDs(j, []string{"fallback"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("应优先读任务 summary：%v", got)
	}
	if got := completedAutoIDs(nil, []string{"fallback"}); !reflect.DeepEqual(got, []string{"fallback"}) {
		t.Fatalf("无任务应回退：%v", got)
	}
}

func TestShortPaths(t *testing.T) {
	paths := []string{filepath.Join("a", "1.flac"), filepath.Join("b", "2.flac"), filepath.Join("c", "3.flac")}
	got := shortPaths(paths, 2)
	if len(got) != 3 || got[0] != "1.flac" || got[2] != "等 3 个" {
		t.Fatalf("shortPaths=%v", got)
	}
}

func TestSnapshotCarriesMessageCode(t *testing.T) {
	j := newTestJob()
	j.SetStageC("扫描", "正在匹配 3 首歌词…", "lyrics_match_start", map[string]any{"n": 3})
	snap := j.Snapshot()
	if snap.MessageCode != "lyrics_match_start" {
		t.Fatalf("message_code=%v", snap.MessageCode)
	}
	if core.NumOr(snap.MessageParams["n"], 0) != 3 {
		t.Fatalf("message_params=%#v", snap.MessageParams)
	}
	j.SetStage("完成", "扫描已取消，曲库未改动")
	snap = j.Snapshot()
	if snap.MessageCode != "" {
		t.Fatalf("固定消息不应带旧 code: %#v", snap)
	}
}

func TestLogCCarriesCode(t *testing.T) {
	j := newTestJob()
	j.LogC("warn", "扫描已取消，曲库未改动", "scan_cancelled")
	last := j.Logs[len(j.Logs)-1]
	if last.LogCode != "scan_cancelled" || last.M != "扫描已取消，曲库未改动" {
		t.Fatalf("log entry=%#v", last)
	}
	j.Logf("info", "扫描已取消，曲库未改动")
	last = j.Logs[len(j.Logs)-1]
	if last.LogCode != "" || last.LogParams != nil {
		t.Fatalf("Logf 不应带 log_code/log_params: %#v", last)
	}
	j.LogP("error", "下载结果：3 首曲库保存失败：磁盘已满", "lyrics_save_failed", map[string]any{"n": 3, "detail": "磁盘已满"})
	last = j.Logs[len(j.Logs)-1]
	if last.LogCode != "lyrics_save_failed" || last.LogParams == nil || core.NumOr(last.LogParams["n"], 0) != 3 {
		t.Fatalf("LogP entry=%#v", last)
	}
}

func TestSetStageCAddsInternalDetailCode(t *testing.T) {
	j := newTestJob()
	params := map[string]any{"detail": "磁盘已满"}
	j.SetStageC("失败", "保存失败：磁盘已满", "scan_save_failed", params)
	snap := j.Snapshot()
	got := snap.MessageParams
	if got["detail_code"] != core.InternalDetailCode {
		t.Fatalf("message_params = %#v", snap.MessageParams)
	}
	if _, ok := params["detail_code"]; ok {
		t.Fatalf("SetStageC 不应修改调用方 map：%#v", params)
	}

	j.SetStageC("失败", "写入失败", "lyrics_write_failed", map[string]any{"detail": "x", "detail_code": "lrc_write_io"})
	got = j.Snapshot().MessageParams
	if got["detail_code"] != "lrc_write_io" {
		t.Fatalf("已有明细码不应被覆盖：%#v", got)
	}
}

func TestJobErrorAndWarnDetailsGetInternalCode(t *testing.T) {
	for _, level := range []string{"error", "warn"} {
		j := newTestJob()
		j.LogP(level, "磁盘已满", "operation_failed", map[string]any{"detail": "磁盘已满"})
		last := j.Logs[len(j.Logs)-1]
		if last.LogParams == nil || last.LogParams["detail_code"] != core.InternalDetailCode {
			t.Fatalf("%s 日志未补明细码：%#v", level, last)
		}
	}
	j := newTestJob()
	j.LogP("error", "写入失败", "lyrics_write_failed", map[string]any{"detail": "x", "detail_code": "lrc_write_io"})
	last := j.Logs[len(j.Logs)-1]
	if last.LogParams == nil || last.LogParams["detail_code"] != "lrc_write_io" {
		t.Fatalf("日志已有明细码不应被覆盖：%#v", last)
	}
}

func TestJobInfoDetailDoesNotBecomeInternalError(t *testing.T) {
	j := newTestJob()
	j.LogP("info", "Song：纯音乐", "verify_item", map[string]any{"name": "Song", "detail": "纯音乐"})
	last := j.Logs[len(j.Logs)-1]
	if last.LogParams == nil || last.LogParams["detail"] != "纯音乐" {
		t.Fatalf("info 日志参数丢失：%#v", last)
	}
	if _, exists := last.LogParams["detail_code"]; exists {
		t.Fatalf("正常 info detail 不应变成内部错误：%#v", last)
	}
}

// 任务标题/请求参数必须在 NewJob 暴露前就绪：暴露后再写会与 /api/jobs 的快照
// 读取形成数据竞争（-race 可复现），快照也可能短暂看到 title_code 有值而
// title_params 为空。占位任务同样必须在暴露前就不持槽位。
func TestJobMetadataInitializedBeforeExposure(t *testing.T) {
	newTestManager(t)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = Default.List()
			}
		}
	}()
	for i := 0; i < 200; i++ {
		j := newJobC("自动刮削", "auto", "auto_scrape_job", map[string]any{"n": i})
		snap := j.Snapshot()
		if snap.TitleCode != "auto_scrape_job" || int(core.NumOr(snap.TitleParams["n"], -1)) != i {
			t.Fatalf("任务暴露时标题参数必须已就绪：%#v", snap)
		}
	}
	close(stop)
	wg.Wait()

	blocked := newBlockedFixJobFor(Default)
	if blocked.scanSlotHeld || blocked.auxSlot != "" {
		t.Fatalf("占位任务从构造起就不应持槽位：scan=%v aux=%q", blocked.scanSlotHeld, blocked.auxSlot)
	}
}
