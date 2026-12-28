package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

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
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("未写响应头时崩溃应返回 500，实际 %d", rec.Code)
		}
		var body errorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("崩溃响应不是 JSON：%v body=%q", err, rec.Body.String())
		}
		if body.OK || body.Code != "internal_error" || body.Kind != "transient" {
			t.Fatalf("崩溃响应字段不对：%+v", body)
		}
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

// 写出响应头（或 Flush 流式响应）之后再 panic：不能追加 500 JSON 污染半截响应，
// 必须中断连接，让客户端看到不完整响应而不是「200 + 完整内容」。
func TestGuardedHandlerPanicAfterWriteAbortsConnection(t *testing.T) {
	useTempLibrary(t)
	srv := httptest.NewServer(GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "partial")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic("写完再崩溃")
	})))
	defer srv.Close()

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(srv.URL + "/api/tracks/page")
	if err != nil {
		return // 连接在收到响应头前就被中断也算正确中断
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if readErr == nil {
		t.Fatalf("已写出响应后 panic 应中断连接，实际完整读完 status=%d body=%q", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "partial") {
		t.Fatalf("应保留已写出的部分响应，实际 %q", body)
	}
}

// 1xx 信息头不提交最终响应，之后 panic 仍应能补 500 JSON。
func TestGuardResponseWriterInformationalHeaderDoesNotCommit(t *testing.T) {
	rec := httptest.NewRecorder()
	gw := &guardResponseWriter{ResponseWriter: rec}
	gw.WriteHeader(http.StatusEarlyHints)
	if gw.wroteHeader {
		t.Fatal("1xx 信息头不应标记最终响应头已写出")
	}
}
