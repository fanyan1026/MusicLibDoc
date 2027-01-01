package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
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

// 停服等待窗口必须覆盖应用侧优雅关闭的最坏耗时：在途 HTTP 请求最多等
// shutdownGrace，随后后台任务最多等 jobsIdleGrace；窗口更短时，正在扫描/写入的
// 升级会在程序自己收尾前被 kill -9。只改了一边时这条测试会拦下来。
func TestFPKStopWaitCoversShutdownBudget(t *testing.T) {
	raw, err := os.ReadFile("../../fpk/cmd/main")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`while \[ "\$waited" -lt (\d+) \];`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal(`未找到停服等待循环（while [ "$waited" -lt N ]）；改写法时请同步更新本测试`)
	}
	wait, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("等待秒数不是整数：%v", err)
	}
	need := int((shutdownGrace + jobsIdleGrace) / time.Second)
	if backgroundStopGrace > shutdownGrace {
		t.Fatalf("后台停止窗口 %v 超过 HTTP 关闭窗口 %v，会拉长优雅关闭总预算", backgroundStopGrace, shutdownGrace)
	}
	if wait < need {
		t.Fatalf("停服只等 %d 秒，小于应用侧优雅关闭最坏 %d 秒（%v + %v）", wait, need, shutdownGrace, jobsIdleGrace)
	}
}
