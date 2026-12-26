package main

import (
	"os"
	"strings"
	"testing"
)

// FPK 启动脚本不能传 --port：go 入口会把显式 --port 当成 CLI 覆盖，导致保存
// 新端口后 /api/config 不提示重启。启动前的 tcp_alive 探活仍保留 $PORT。
func TestFPKLauncherDoesNotForcePortFlag(t *testing.T) {
	raw, err := os.ReadFile("../../fpk/cmd/main")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	if strings.Contains(script, "--port") {
		t.Fatal("FPK 启动命令不应传递 --port，端口由 port 文件与环境变量解析")
	}
	if got := strings.Count(script, `--data-dir "$TRIM_PKGVAR"`); got != 3 {
		t.Fatalf("应有 3 条启动命令保留 --data-dir，实际 %d", got)
	}
	if !strings.Contains(script, `tcp_alive "$PROBE_HOST" "$PORT"`) {
		t.Fatal("启动前仍应使用解析出的 $PORT 做端口探活")
	}
}
