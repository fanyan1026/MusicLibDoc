package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// handler 崩溃时要在日志里留下「方法 + 路径 + 栈」，否则前端只看到「请求失败」，
// 运维也对不上是哪一次请求把服务打崩的。
func TestGuardedHandlerLogsPanicWithPath(t *testing.T) {
	useTempLibrary(t)
	store.SyncLogs()

	h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("测试用崩溃")
	}))
	func() {
		// 崩溃不能逃出这层包装，否则 net/http 只会断开连接、日志里也没有我们的行。
		defer func() {
			if rec := recover(); rec != nil {
				t.Fatalf("GuardedHandler 应吞掉 panic 并记录，实际逃出：%v", rec)
			}
		}()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tracks/page?x=1", nil))
	}()

	store.SyncLogs()
	b, err := os.ReadFile(store.LogFile())
	if err != nil {
		t.Fatalf("读取运行日志失败：%v", err)
	}
	log := string(b)
	for _, want := range []string{"[ERROR]", "HTTP 处理崩溃", "GET", "/api/tracks/page", "测试用崩溃"} {
		if !strings.Contains(log, want) {
			t.Fatalf("崩溃日志应包含 %q，实际：%s", want, log)
		}
	}
}
