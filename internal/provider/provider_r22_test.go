package provider

// r22 修复轮的三条守卫：QQ 专辑详情的错误码、单曲检索的总预算、检索期网络失败的
// 可取消性。都用真实返回体形状（平台报错时 HTTP 200 + 空 data）构造。

import (
	"context"
	"testing"
	"time"
)

// 平台报错（code != 0）不能被当成「专辑存在但 0 首」。
func TestParseQQAlbumDetailRejectsErrorCode(t *testing.T) {
	errBody := []byte(`{"req_0":{"code":1000,"data":{}}}`)
	if got := ParseQQMusicuAlbumDetail(errBody); got != nil {
		t.Fatalf("code=1000 应返回 nil，实际 %+v", got)
	}
	empty := []byte(`{"req_0":{"code":0,"data":{}}}`)
	if got := ParseQQMusicuAlbumDetail(empty); got != nil {
		t.Fatalf("空专辑名且无歌应返回 nil，实际 %+v", got)
	}
	ok := []byte(`{"req_0":{"code":0,"data":{"basicInfo":{"albumName":"范特西","publishDate":"2001-09-14"},"songList":[{"name":"双截棍","mid":"m1","interval":231.5}]}}}`)
	got := ParseQQMusicuAlbumDetail(ok)
	if got == nil || got.Name != "范特西" || len(got.Songs) != 1 {
		t.Fatalf("正常返回体解析失败：%+v", got)
	}
}

// 检索预算必须真的给 ctx 加时限，并且清理后不残留注册项。
func TestWithSearchBudgetBoundsContext(t *testing.T) {
	cfg := Obj{"providers": Obj{}}
	scfg, done := WithSearchBudget(cfg)
	ctx := ctxOf(scfg)
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("检索 cfg 的上下文必须带截止时间")
	}
	if _, ok := cfg[requestCtxKey]; ok {
		t.Fatal("原 cfg 不应被写入运行时键")
	}
	done()
	if err := ctx.Err(); err == nil {
		t.Fatal("清理后上下文应已取消")
	}
	if v, ok := scfg[requestCtxKey].(string); ok {
		if _, loaded := requestCtxs.Load(v); loaded {
			t.Fatal("清理后注册表不应残留")
		}
	}
}

// 任务被取消时，检索上下文的错误立刻可见（各源的重试循环靠它提前退出）。
func TestSearchBudgetInheritsTaskCancel(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	cfg, doneTask := WithCtx(Obj{}, base)
	defer doneTask()
	scfg, doneBudget := WithSearchBudget(cfg)
	defer doneBudget()
	cancel()
	if err := ctxOf(scfg).Err(); err == nil {
		t.Fatal("任务取消后检索上下文应立刻取消")
	}
	// 预算不改变总时长语义：最多 SearchBudget。
	if d, ok := ctxOf(scfg).Deadline(); ok && time.Until(d) > SearchBudget {
		t.Fatalf("预算超出 SearchBudget：%v", time.Until(d))
	}
}
