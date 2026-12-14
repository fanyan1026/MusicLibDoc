package match

// pickLog 的兜底分支：PickLyric 在任务里被调用时传 nil logf（后台任务不逐条写
// 用户日志），此时必须落到空实现，不能把 nil 传出去导致取词路径直接 panic。

import "testing"

func TestPickLogFallsBackToNoop(t *testing.T) {
	emit := pickLog(nil)
	if emit == nil {
		t.Fatal("nil logf 必须回落到空实现")
	}
	emit("warn", "这条日志应当被丢弃而不是 panic")

	var got []string
	pickLog(func(level, msg string) { got = append(got, level+":"+msg) })("info", "hi")
	if len(got) != 1 || got[0] != "info:hi" {
		t.Fatalf("传入的 logf 应原样转发：%v", got)
	}
}
