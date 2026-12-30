package albummeta

// 候选检索的外壳：全平台关闭时不应联网，也不能返回 nil 结构或丢字段。
// 曲目不存在那条已有测试，这里只补「空来源」这条正常路径。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestCandidatesPayloadAllSourcesOff(t *testing.T) {
	old := TrackByID
	TrackByID = func(id string) (model.Track, bool) {
		return codec.TrackFromObj(map[string]any{"id": id, "title": "歌", "artist": "某人", "album": "", "path": ""}), true
	}
	t.Cleanup(func() { TrackByID = old })

	cfg := map[string]any{}
	prov := map[string]any{}
	for _, s := range provider.Sources() {
		prov[s.Name] = false
	}
	cfg["providers"] = prov

	got, err := CandidatesPayload(testRuntime(cfg), CandidateQuery{TrackID: "x"})
	if err != nil {
		t.Fatalf("全平台关闭时不该报错：%v", err)
	}
	if got == nil {
		t.Fatal("返回结构不能是 nil")
	}
	cands, _ := got["candidates"].([]interface{})
	if len(cands) != 0 {
		t.Fatalf("没有来源时不该有候选：%v", cands)
	}
	q, _ := got["query"].(map[string]any)
	if q == nil || q["title"] != "歌" {
		t.Fatalf("应回传实际检索词：%v", got["query"])
	}
	if _, ok := got["errors"]; !ok {
		t.Fatalf("errors 字段必须在：%v", got)
	}
	if _, ok := got["error_items"]; !ok {
		t.Fatalf("error_items 字段必须在：%v", got)
	}
}

func TestCandidateSourceFilter(t *testing.T) {
	if got := candidateSourceFilter(CandidateQuery{}); got != nil {
		t.Fatalf("空 sources 应表示全部来源：%v", got)
	}
	if got := candidateSourceFilter(CandidateQuery{Sources: " all "}); got != nil {
		t.Fatalf("all 应表示全部来源：%v", got)
	}
	if got := candidateSourceFilter(CandidateQuery{Sources: " , , "}); got != nil {
		t.Fatalf("空分隔应表示全部来源：%v", got)
	}
	got := candidateSourceFilter(CandidateQuery{Sources: " netease , qq "})
	if len(got) != 2 || !got["netease"] || !got["qq"] {
		t.Fatalf("来源过滤解析错误：%v", got)
	}
}
