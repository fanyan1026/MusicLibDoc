package main

// main.go / serve.go / bootstrap.go 这些「只在启动时跑一次」的代码过去完全靠
// 安装到飞牛后手动验证：--add-music-dir 是否保留旧目录、--reset-auth 是否真的
// 清掉了 token、优雅关闭是否还在等后台任务收尾。这里把它们变成可回归的用例。
//
// 不覆盖的地方：会 os.Exit 的分支（写配置失败、端口占用、网关 Socket 权限失败）
// 在进程内无法断言，仍靠 E2E 与安装脚本验证。

import (
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// withDataDir 把数据目录指向临时目录，避免用例互相污染 config.json。
func withDataDir(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
}

func TestInitDataDirCreatesOrWarnsWithoutBlocking(t *testing.T) {
	t.Run("creates", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "nested", "data")
		t.Setenv("TRIM_PKGVAR", dir)
		store.InitPathsForTest()
		initDataDir()
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Fatalf("数据目录应被创建：err=%v", err)
		}
	})
	t.Run("warns", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TRIM_PKGVAR", filepath.Join(blocker, "data"))
		store.InitPathsForTest()
		initDataDir() // 父路径是文件时失败只告警，不 panic、不退出
		if _, err := os.Stat(filepath.Join(blocker, "data")); err == nil {
			t.Fatal("创建失败时不应出现数据目录")
		}
	})
}

func TestResolveBindPrefersFlagThenEnv(t *testing.T) {
	t.Setenv("MUSICLIB_BIND", " 127.0.0.1 ")
	if got := resolveBind(" 192.168.0.50 "); got != "192.168.0.50" {
		t.Fatalf("命令行绑定地址未生效或未裁剪空白：%q", got)
	}
	if got := resolveBind(""); got != "127.0.0.1" {
		t.Fatalf("环境变量作为兜底时未生效：%q", got)
	}
	t.Setenv("MUSICLIB_BIND", "   ")
	if got := resolveBind(""); got != defaultBind {
		t.Fatalf("绑定地址缺失时应回退 %s，实际 %q", defaultBind, got)
	}
}

func TestHasFlagMatchesSingleAndDoubleDash(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()

	os.Args = []string{"musiclibdoc", "--serve", "--reset-auth", "--set-password=abc"}
	for _, name := range []string{"serve", "reset-auth", "set-password"} {
		if !hasFlag(name) {
			t.Fatalf("--%s 应被识别为存在", name)
		}
	}
	if hasFlag("add-music-dir") {
		t.Fatal("未传入的参数不应被判为存在")
	}
	if hasFlag("serve-all") || hasFlag("reset") {
		t.Fatal("前缀近似但不是同一个参数，不能误判")
	}

	os.Args = []string{"musiclibdoc", "-serve"}
	if !hasFlag("serve") {
		t.Fatal("单横线 -serve 也应被识别")
	}
	os.Args = []string{"musiclibdoc"}
	if hasFlag("serve") {
		t.Fatal("没有参数时不应返回 true")
	}
}

func TestToAnySliceKeepsOrderAndEmptyNotNil(t *testing.T) {
	got := toAnySlice([]string{"a", "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("转换结果异常：%v", got)
	}
	empty := toAnySlice(nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空切片应返回非 nil 空切片（JSON 才能序列化成 []）：%v", empty)
	}
}

func TestTuneGCIgnoresInvalidEnvAndAppliesValid(t *testing.T) {
	prevPercent := debug.SetGCPercent(100)
	defer debug.SetGCPercent(prevPercent)
	// SetMemoryLimit 没有读取接口：传 -1 表示「关闭软上限」并返回旧值，
	// 所以这里用「先关闭、再看当前值」的方式断言效果。
	prevLimit := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prevLimit)

	t.Setenv("MUSICLIB_GOGC", "not-a-number")
	t.Setenv("MUSICLIB_MEM_LIMIT", "-3")
	tuneGC()
	// 无效 GOGC 走默认 50：把当前值换成 50 时，返回的旧值应正好是 50。
	if debug.SetGCPercent(50) != 50 {
		t.Fatal("无效 GOGC 应回落到默认 50")
	}
	if limit := debug.SetMemoryLimit(-1); limit != math.MaxInt64 {
		t.Fatalf("非正数内存上限不应启用软上限（应为关闭态），实际 %d", limit)
	}

	t.Setenv("MUSICLIB_GOGC", " 20 ")
	t.Setenv("MUSICLIB_MEM_LIMIT", " 512 ")
	tuneGC()
	if limit := debug.SetMemoryLimit(-1); limit != 512<<20 {
		t.Fatalf("内存上限应按 MiB 解释，实际 %d", limit)
	}
}

func TestSecureLogFileCreatesPrivateLog(t *testing.T) {
	withDataDir(t)
	if err := secureLogFile(); err != nil {
		t.Fatalf("创建启动日志失败：%v", err)
	}
	st, err := os.Stat(store.LogFile())
	if err != nil {
		t.Fatalf("日志文件不存在：%v", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("日志权限应为 0600，实际 %v", st.Mode().Perm())
	}
}

func TestApplyMusicDirFlagsMergesDedupesAndOverrides(t *testing.T) {
	withDataDir(t)
	base := t.TempDir()
	// applyMusicDirFlags 保存后等待后台探测收敛；这里再兜底一次，且注册晚于
	// base 的 TempDir 清理（LIFO），保证等待先执行。
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	lib1 := filepath.Join(base, "Lib1")
	lib2 := filepath.Join(base, "Lib2")
	for _, d := range []string{lib1, lib2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if ok := applyMusicDirFlags("", "", true); !ok {
		t.Fatal("两个参数都为空时应继续起服务")
	}
	if err := store.SaveConfig(map[string]any{"music_dirs": []any{lib1}}); err != nil {
		t.Fatal(err)
	}
	// 追加：保留旧目录、忽略空段、重复只记一次；serve=false 表示动作完成后不再起服务
	if ok := applyMusicDirFlags(" "+lib1+" ; "+lib2+"\n"+lib2+";; ", "", false); ok {
		t.Fatal("--add-music-dir 且未带 --serve 时应返回 false")
	}
	dirs := store.MusicDirs(store.LoadConfig())
	if len(dirs) != 2 || dirs[0] != lib1 || dirs[1] != lib2 {
		t.Fatalf("追加音乐目录结果异常：%v", dirs)
	}
	cfg := store.LoadConfig()
	if _, ok := cfg["providers"]; !ok {
		t.Fatal("首次写入音乐目录时应补默认歌词源")
	}
	if _, ok := cfg["min_match_score"]; !ok {
		t.Fatal("首次写入音乐目录时应补默认匹配阈值")
	}

	// 覆盖：丢弃旧目录
	onlyA := filepath.Join(base, "OnlyA")
	onlyB := filepath.Join(base, "OnlyB")
	if ok := applyMusicDirFlags("", onlyA+"\r\n"+onlyB, true); !ok {
		t.Fatal("带 --serve 时应继续起服务")
	}
	dirs = store.MusicDirs(store.LoadConfig())
	if len(dirs) != 2 || dirs[0] != onlyA || dirs[1] != onlyB {
		t.Fatalf("--set-music-dirs 应整体覆盖，实际 %v", dirs)
	}
}

func TestResolveMusicDirFlagsRejectsInvalidInputs(t *testing.T) {
	valid := filepath.Join(t.TempDir(), "music")
	for _, tc := range []struct {
		name     string
		add, set string
		existing []string
	}{
		{"相对路径", "relative/music", "", nil},
		{"相对父目录", "..", "", nil},
		{"根目录", string(os.PathSeparator), "", nil},
		{"空覆盖", "", " ; \n ", []string{valid}},
		{"空追加", " ; \n ", "", []string{valid}},
	} {
		if _, err := resolveMusicDirFlags(tc.add, tc.set, tc.existing); err == nil {
			t.Fatalf("%s 应被拒绝", tc.name)
		}
	}
	dirs, err := resolveMusicDirFlags(" "+valid+" ; "+valid+" ;", "", nil)
	if err != nil {
		t.Fatalf("合法绝对路径不应被拒绝：%v", err)
	}
	if len(dirs) != 1 || dirs[0] != filepath.Clean(valid) {
		t.Fatalf("合法路径应去重并规范化，实际 %v", dirs)
	}
}

// 同时传多个管理动作且没带 --serve：前面的动作返回 false 不能把后面的动作跳过。
func TestApplyCLIActionsRunsAllActionsBeforeStopping(t *testing.T) {
	withDataDir(t)
	cliLib := filepath.Join(t.TempDir(), "CLILib")
	o := &cliOptions{setMusic: cliLib, username: "engineer", serve: false}
	if applyCLIActions(o) {
		t.Fatal("管理动作完成且未带 --serve 时应返回 false，不再起服务")
	}
	cfg := store.LoadConfig()
	if dirs := store.MusicDirs(cfg); len(dirs) != 1 || dirs[0] != cliLib {
		t.Fatalf("音乐目录动作被跳过：%v", dirs)
	}
	if got := core.CfgStr(cfg, "username"); got != "engineer" {
		t.Fatalf("管理员账号动作被跳过：%q", got)
	}
}

func TestApplyAdminFlagsSetsUserAndPassword(t *testing.T) {
	withDataDir(t)
	if ok := applyAdminFlags("", "", false); !ok {
		t.Fatal("两个参数都为空时应继续起服务")
	}
	if ok := applyAdminFlags(" engineer ", "", false); ok {
		t.Fatal("只设账号且未带 --serve 时应返回 false")
	}
	if got := core.CfgStr(store.LoadConfig(), "username"); got != "engineer" {
		t.Fatalf("账号未裁剪空白或未写入：%q", got)
	}
	const strong = "MusicLib-2026!"
	if ok := applyAdminFlags("", strong, true); !ok {
		t.Fatal("带 --serve 时应继续起服务")
	}
	cfg := store.LoadConfig()
	if cfg["must_change_password"] != false {
		t.Fatal("安装向导设置密码后不应再要求改密")
	}
	if core.CfgStr(cfg, "username") != "engineer" {
		t.Fatal("设置密码不应覆盖已有账号名")
	}
	if _, err := os.Stat(store.InitialPasswordPath()); !os.IsNotExist(err) {
		t.Fatalf("设置密码后应删除初始密码文件：%v", err)
	}
}

func TestApplyResetAuthClearsOrReplacesCredentials(t *testing.T) {
	withDataDir(t)
	if ok := applyResetAuth("", false, false); !ok {
		t.Fatal("未带 --reset-auth 时应继续起服务")
	}
	if err := store.SaveConfig(map[string]any{
		"username":             "engineer",
		"access_token":         "plain-token",
		"access_token_hash":    "hashed-token",
		"must_change_password": true,
	}); err != nil {
		t.Fatal(err)
	}
	// 空值重置 = 关闭密码：凭证清空（LoadConfig 会补默认空串，所以断言值而不是键存在），
	// 下次启动才会重新生成管理员与初始密码
	if ok := applyResetAuth("", true, false); ok {
		t.Fatal("空值重置且未带 --serve 时应返回 false")
	}
	cfg := store.LoadConfig()
	if core.CfgStr(cfg, "access_token") != "" || core.CfgStr(cfg, "access_token_hash") != "" {
		t.Fatalf("重置登录后凭证未清空：token=%q hash=%q",
			core.CfgStr(cfg, "access_token"), core.CfgStr(cfg, "access_token_hash"))
	}
	if core.CfgStr(cfg, "must_change_password") != "" || cfg["must_change_password"] == true {
		t.Fatal("重置登录后不应残留强制改密标记")
	}
	// 带密码重置：写入哈希、清掉改密标记
	if ok := applyResetAuth("Reset-Pass-2026", true, true); !ok {
		t.Fatal("带 --serve 时应继续起服务")
	}
	cfg = store.LoadConfig()
	if cfg["must_change_password"] != false {
		t.Fatal("重置密码后不应再要求改密")
	}
	if core.CfgStr(cfg, "access_token") != "" {
		t.Fatal("重置密码不应保留明文 access_token")
	}
	if core.CfgStr(cfg, "access_token_hash") == "" {
		t.Fatal("重置密码应写入 access_token_hash")
	}
	if core.CfgStr(cfg, "username") != "engineer" {
		t.Fatal("重置登录不应丢掉已有账号名")
	}
}

func TestWaitJobsIdleReturnsImmediatelyWhenIdle(t *testing.T) {
	withDataDir(t)
	start := time.Now()
	waitJobsIdle(50*time.Millisecond, nil)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("没有后台任务时应收手立即返回，实际耗时 %v", elapsed)
	}
}

func TestWaitJobsIdleWaitsForBusyJobThenGivesUp(t *testing.T) {
	withDataDir(t)
	token, ok := jobs.ClaimScanSlot("test-busy")
	if !ok {
		t.Fatal("扫描槽位空闲时应能占用")
	}
	defer jobs.ReleaseScanSlot("test-busy", token)

	start := time.Now()
	waitJobsIdle(100*time.Millisecond, nil)
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("有后台任务时不应立刻退出，实际耗时 %v", elapsed)
	}
}

func TestWaitJobsIdleWaitsForManagedJobWithoutBusyFlag(t *testing.T) {
	withDataDir(t)
	mgr := jobs.NewManager()
	j := mgr.NewJob("verify", "verify")
	j.SetStatus("running")
	defer j.SetStatus("done")

	start := time.Now()
	waitJobsIdle(80*time.Millisecond, mgr)
	if elapsed := time.Since(start); elapsed < 80*time.Millisecond {
		t.Fatalf("有元数据任务运行时不应立刻退出，实际耗时 %v", elapsed)
	}

	// 任务结束后等待应立即返回，不能把已完成任务当作仍活跃。
	j.SetStatus("done")
	start = time.Now()
	waitJobsIdle(200*time.Millisecond, mgr)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("任务已结束后应立即返回，实际耗时 %v", elapsed)
	}
}

func TestRunServersServesThenShutsDownOnCancel(t *testing.T) {
	withDataDir(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runServers(ctx, srv, ln, nil, nil, nil) }()

	url := "http://" + ln.Addr().String() + "/"
	client := &http.Client{Timeout: 2 * time.Second}
	served := false
	for i := 0; i < 40 && !served; i++ {
		resp, reqErr := client.Get(url)
		if reqErr != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && string(body) == "ok" {
			served = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !served {
		cancel()
		<-done
		t.Fatal("cancel 之前服务一直没有正常响应")
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("收到退出信号时应返回 0，实际 %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("优雅关闭超时，runServers 没有返回")
	}
	if c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		c.Close()
		t.Fatal("关闭后端口仍可连接")
	}
}

func TestRunServersReportsListenerError(t *testing.T) {
	withDataDir(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// 先关掉监听器再交给 runServers：Serve 立刻返回非 ErrServerClosed 的错误，
	// 覆盖「服务异常退出」分支（真实场景是端口被外部释放、fd 失效）。
	_ = ln.Close()
	srv := &http.Server{Handler: http.NotFoundHandler()}
	if code := runServers(context.Background(), srv, ln, nil, nil, nil); code != 1 {
		t.Fatalf("监听器报错时应返回退出码 1，实际 %d", code)
	}
}

// 关闭开始后两个监听都应尽快停止接收新连接，不能被某个仍在处理的请求拖住；
// 在途请求本身仍正常收尾。
func TestRunServersShutdownClosesListenersWhileRequestInFlight(t *testing.T) {
	withDataDir(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gwLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte("ok"))
	})}
	gwSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("gw"))
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runServers(ctx, srv, ln, gwSrv, gwLn, nil) }()

	reqDone := make(chan error, 1)
	go func() {
		resp, reqErr := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + ln.Addr().String() + "/slow")
		if reqErr == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		reqDone <- reqErr
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("在途请求没有进入处理器")
	}

	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for {
		closed := true
		for _, addr := range []string{ln.Addr().String(), gwLn.Addr().String()} {
			if c, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond); dialErr == nil {
				_ = c.Close()
				closed = false
			}
		}
		if closed {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			<-done
			t.Fatal("关闭开始后监听端口仍可连接")
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	if reqErr := <-reqDone; reqErr != nil {
		t.Fatalf("在途请求应收尾成功：%v", reqErr)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("正常关闭应返回 0，实际 %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("释放请求后 runServers 应正常返回")
	}
}

// shortSockPath 在系统临时目录根下建一个短名子目录再拼 socket 路径。
// Windows 的 AF_UNIX 有 108 字节上限，t.TempDir() 拼出来往往超限，
// 会把本该覆盖的分支变成 skip。
func shortSockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.TempDir(), "mls")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "a.sock")
}

func TestOpenListenersPortConflictKeepsGatewaySocket(t *testing.T) {
	withDataDir(t)
	sockPath := shortSockPath(t)
	// 用一个开着的老监听器模拟「上一版留下的 Socket 文件」：端口冲突时它必须原样留着，
	// 否则旧进程的 fd 挂在已 unlink 的 inode 上，桌面图标会一直 ECONNREFUSED。
	probe, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skipf("当前平台不支持 Unix Socket，跳过：%v", err)
	}
	defer probe.Close()
	if _, err := os.Lstat(sockPath); err != nil {
		t.Fatalf("预置 Socket 文件失败：%v", err)
	}

	// 占住一个端口，模拟旧进程还活着
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	busyPort := busy.Addr().(*net.TCPAddr).Port

	tcpLn, gwLn, err := openListeners("127.0.0.1", busyPort, sockPath)
	if err == nil {
		if gwLn != nil {
			gwLn.Close()
		}
		tcpLn.Close()
		t.Fatal("端口被占用时 openListeners 应报错")
	}
	if !strings.Contains(err.Error(), "监听 TCP 端口失败") {
		t.Fatalf("错误信息应说明是 TCP 端口失败：%v", err)
	}
	if _, statErr := os.Lstat(sockPath); statErr != nil {
		t.Fatalf("端口冲突时不应动网关 Socket：%v", statErr)
	}
}

func TestOpenListenersReleasesPortWhenSocketPathIsNotSocket(t *testing.T) {
	withDataDir(t)
	sockPath := filepath.Join(t.TempDir(), "app.sock")
	if err := os.WriteFile(sockPath, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 先拿一个空闲端口号，再释放，用它的号码给 openListeners
	tmp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := tmp.Addr().(*net.TCPAddr).Port
	_ = tmp.Close()

	if _, _, err := openListeners("127.0.0.1", port, sockPath); err == nil {
		t.Fatal("Socket 路径是普通文件时应报错")
	}
	if body, err := os.ReadFile(sockPath); err != nil || string(body) != "keep-me" {
		t.Fatalf("普通文件不应被删除：body=%q err=%v", body, err)
	}
	// TCP 监听器必须已释放：同一端口应能立刻重新绑定
	again, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("失败路径没有释放 TCP 端口：%v", err)
	}
	again.Close()
}

func TestOpenListenersWithoutSocketPath(t *testing.T) {
	withDataDir(t)
	tcpLn, gwLn, err := openListeners("127.0.0.1", 0, "")
	if err != nil {
		t.Fatalf("不带网关参数时应只起 TCP：%v", err)
	}
	defer tcpLn.Close()
	if gwLn != nil {
		gwLn.Close()
		t.Fatal("socketPath 为空时不应创建网关监听器")
	}
}

func TestOpenListenersCreatesGatewaySocketWithPrivateMode(t *testing.T) {
	withDataDir(t)
	sockPath := shortSockPath(t)
	tcpLn, gwLn, err := openListeners("127.0.0.1", 0, sockPath)
	if err != nil {
		t.Skipf("当前平台不支持 Unix Socket，跳过：%v", err)
	}
	defer tcpLn.Close()
	defer gwLn.Close()
	st, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("网关 Socket 未创建：%v", err)
	}
	if st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("网关路径不是 Socket：%v", st.Mode())
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("网关 Socket 权限应为 0600，实际 %v", st.Mode().Perm())
	}
}

func TestMainVersionFlagPrintsVersionAndReturns(t *testing.T) {
	// main() 会向全局 flag.CommandLine 注册参数，一个进程只能调一次，
	// 这个用例必须独占：它验证 --version 走的是「打印后正常返回」而不是继续起服务。
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"musiclibdoc", "--version"}

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	main()
	_ = w.Close()
	os.Stdout = oldStdout
	out := <-done
	if !strings.Contains(out, core.Version) {
		t.Fatalf("--version 应打印版本号 %s，实际输出 %q", core.Version, out)
	}
}

func TestRunServersShutsDownGatewayListener(t *testing.T) {
	withDataDir(t)
	sockPath := shortSockPath(t)
	gwLn, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skipf("当前平台不支持 Unix Socket，跳过：%v", err)
	}
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		gwLn.Close()
		t.Fatal(err)
	}
	gwSrv := &http.Server{Handler: http.NotFoundHandler()}
	srv := &http.Server{Handler: http.NotFoundHandler()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runServers(ctx, srv, tcpLn, gwSrv, gwLn, nil) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("网关监听器关闭时应返回 0，实际 %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("带网关的优雅关闭超时")
	}
}
