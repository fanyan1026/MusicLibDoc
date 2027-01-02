package main

// HTTP 服务装配：网关 Unix Socket 与局域网 TCP 端口共用同一套 handler，
// 超时配置集中在 serveConfig。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"

	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/cue"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func removeStaleSocket(path string) error {
	return removeStaleSocketWithProbe(path, socketAlive)
}

func removeStaleSocketWithProbe(path string, probe func(string) (bool, error)) error {
	return removeStaleSocketWithOps(path, probe, os.Lstat, os.Remove)
}

// removeStaleSocketWithOps 把文件系统操作作为参数注入，便于测试「Lstat 与删除
// 之间路径被替换」的竞态。清理前必须保留原 Socket 的 FileInfo，探活确认无人
// 监听后再复核一次类型与同一文件身份（os.SameFile），不一致就拒绝删除：
// 宁可启动失败，也不能删掉别的进程刚建立的新 Socket 或普通文件。
// 探活期间另建硬链接固定旧 inode，防止路径被移除后文件系统复用同一 inode，
// 让 os.SameFile 把新 Socket 误判成旧 Socket。
func removeStaleSocketWithOps(path string, probe func(string) (bool, error), lstat func(string) (os.FileInfo, error), remove func(string) error) error {
	before, err := lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if before.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("路径已存在且不是 Unix Socket，拒绝删除：%s", path)
	}
	anchor, pinned, perr := pinSocketInode(path)
	if perr != nil {
		if errors.Is(perr, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("无法固定 Socket 身份，拒绝删除（%v）：%s", perr, path)
	}
	if anchor != "" {
		defer func() { _ = os.Remove(anchor) }()
		if !os.SameFile(before, pinned) || pinned.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("socket 路径在探活前发生变化，拒绝删除：%s", path)
		}
	}
	// 先探活：能连上说明另一个实例正在监听（典型是双实例启动），此时删掉
	// 旧 socket 会让两个进程同时写 config/tracks/intake，必须拒绝。
	// 只有明确收到 ECONNREFUSED 才证明 socket 无监听可清理；超时、权限不足、
	// 资源耗尽等拨号错误不能当作 stale，否则会误删活跃实例的 socket。
	alive, derr := probe(path)
	if derr == nil && alive {
		return fmt.Errorf("已有进程在监听该 Socket（疑似重复启动），拒绝删除：%s", path)
	}
	if derr == nil {
		return fmt.Errorf("探活未给出确定结果，拒绝删除：%s", path)
	}
	if errors.Is(derr, fs.ErrNotExist) {
		// Lstat 后、拨号前路径被并发清理：目标已不存在，无需再删。
		return nil
	}
	if !isStaleSocketDialError(derr) {
		return fmt.Errorf("无法确认网关 Socket 是否可清理（%v），拒绝删除：%s", derr, path)
	}
	// 探活期间路径可能被替换（新实例重建、外部脚本覆盖等）。删除前复核：
	// 仍是 Socket 且与最初 Lstat 是同一个文件，才允许删除。
	after, aerr := lstat(path)
	if os.IsNotExist(aerr) {
		// 已被其他进程清理掉：无需再删，也不能对可能新出现的路径动手。
		return nil
	}
	if aerr != nil {
		return fmt.Errorf("清理前复核 Socket 状态失败（%v），拒绝删除：%s", aerr, path)
	}
	if after.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("socket 路径在探活期间被替换为非 Socket 文件，拒绝删除：%s", path)
	}
	if !os.SameFile(before, after) {
		return fmt.Errorf("socket 路径在探活期间被替换为新文件，拒绝删除：%s", path)
	}
	if err := remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// socketAlive 用一次短超时拨号判断 Unix Socket 背后是否还有进程。
func socketAlive(path string) (bool, error) {
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err != nil {
		return false, err
	}
	_ = conn.Close()
	return true, nil
}

// waitJobsIdle 给后台任务一个收尾窗口：标签写入是「staging → rename」，
// 扫描/整理还在写库或改名时直接退出会留下 .mltx 留底或中间态。
// 只等有限时间，长扫描不必把停止流程拖到超时。
func waitJobsIdle(limit time.Duration, mgr *jobs.Manager) {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if !jobs.AnyJobBusy() && (mgr == nil || !mgr.HasActiveJobs()) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	store.Logf("WARN", "仍有后台任务在运行，已到关闭等待上限，强制退出")
}

// listenerError 说明是哪一步没占上坑。step 是只进启动日志的中文前缀，
// 不是 API 响应文案，所以故意不走错误码体系（文禁只拦会进界面的文本）。
type listenerError struct {
	step string
	err  error
}

func (e *listenerError) Error() string { return e.step + e.err.Error() }
func (e *listenerError) Unwrap() error { return e.err }

// openListeners 按「先 TCP、后网关 Socket」的顺序占坑，任一失败都释放已开的监听器
// 并把失败步骤交给调用方打印。
//
// 顺序很重要：若先替换 socket、最后才发现端口被旧进程占用，新进程退出后网关指向
// 的是新 socket 文件，而旧进程的监听 fd 还挂在已 unlink 的旧 inode 上，
// 桌面图标会一直 ECONNREFUSED。端口冲突必须发生在动 gateway 之前。
func openListeners(bind string, port int, socketPath string) (net.Listener, net.Listener, error) {
	tcpLn, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		return nil, nil, &listenerError{"监听 TCP 端口失败：", err}
	}
	if socketPath == "" {
		return tcpLn, nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o750); err != nil {
		_ = tcpLn.Close()
		return nil, nil, &listenerError{"创建网关 Socket 目录失败：", err}
	}
	if err := removeStaleSocket(socketPath); err != nil {
		_ = tcpLn.Close()
		return nil, nil, &listenerError{"清理网关 Socket 失败：", err}
	}
	gwLn, err := net.Listen("unix", socketPath)
	if err != nil {
		_ = tcpLn.Close()
		return nil, nil, &listenerError{"监听网关 Socket 失败：", err}
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = gwLn.Close()
		_ = tcpLn.Close()
		return nil, nil, &listenerError{"设置网关 Socket 权限失败，拒绝以默认权限继续监听：", err}
	}
	return tcpLn, gwLn, nil
}

// newHTTPServer 统一 TCP 与网关 Socket 两个监听的超时与头部上限配置。
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

func startServers(port int, bind, socketPath string) {
	// 进程级实例锁覆盖整个启动关键区（以及运行期）：同一数据目录只允许一个
	// 服务实例，防止双实例同时清理对方刚建立的 Socket 或并发改写账本/配置。
	instanceLock, lockErr := acquireInstanceLock(store.DataDir())
	if lockErr != nil {
		fmt.Println("获取实例锁失败（可能已有另一个 MusicLibDoc 实例在运行）：", lockErr)
		store.SyncLogs()
		os.Exit(1)
	}
	defer instanceLock.Release()
	// 官方授权路径：系统设置里授权给本应用的目录自动成为音乐目录候选。
	store.AdoptAuthorizedPaths()
	// 上次进程在 CUE 覆盖提交的两次 rename 之间被杀时，正式分轨名会短暂缺失、
	// 旧文件留在隐藏备份里；启动时先按恢复清单搬回，再开放服务。
	if err := cue.RecoverPending(); err != nil {
		store.Logf("WARN", "恢复上次未完成的 CUE 切分备份失败: "+err.Error())
	}
	// 上次进程停在「文件已搬、账本没写」之间时，意图日志里会留下只有 begin 的
	// 记录：列进日志供人工核对，不做任何自动补写。
	logUnfinishedIntents()
	app.InstallLibraryViewBuilders()
	httpapi.LoadLoginState()
	jobsManager := jobs.NewManager()
	h := httpapi.HandlerWithManager(webFS, jobsManager)

	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	tcpLn, gwLn, err := openListeners(bind, port, socketPath)
	if err != nil {
		fmt.Println(err.Error())
		store.SyncLogs()
		os.Exit(1)
	}
	// 记录实际监听成功的端口：设置页展示当前端口、保存端口后的重启提示都以它为准。
	httpapi.SetRunningListenPort(port)

	srv := newHTTPServer(h)
	srv.Addr = addr
	var gwSrv *http.Server
	if gwLn != nil {
		// 飞牛统一网关：只监听数据目录 app.sock，由飞牛校验登录态后转发。
		// 同一进程仍保留 TCP 端口，供应用中心端口检查和局域网直连使用。
		gwSrv = newHTTPServer(httpapi.WithGatewayPrefix(h, httpapi.GatewayPrefix))
		fmt.Printf("MusicLibDoc %s gateway on unix:%s%s (data: %s)\n", core.Version, socketPath, httpapi.GatewayPrefix, store.DataDir())
	}
	fmt.Printf("MusicLibDoc %s listening on http://%s (data: %s)\n", core.Version, addr, store.DataDir())
	log.Printf("ready")
	jobsManager.StartMusicWatcher()
	// 自动入库默认关闭，开启后每分钟检查一次「待整理」；只搬识别完整且无冲突的文件。
	jobsManager.StartAutoIngest()

	// SIGTERM/SIGINT 优雅退出：先停止接受新请求，等在途请求收尾，再刷日志。
	// 否则升级/容器停止直接 kill，.mltx 事务留底、改名中间态和最后几行日志都会丢。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	exitCode := runServers(ctx, srv, tcpLn, gwSrv, gwLn, jobsManager)
	store.SyncLogs()
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

// 优雅关闭的时间预算：收到退出信号后，同时关闭 HTTP 监听收尾在途请求（最多
// shutdownGrace）与取消后台循环（最多 backgroundStopGrace，小于等于 HTTP 窗口，
// 不拉长总预算），随后给后台任务最多 jobsIdleGrace 等空闲。最坏总耗时仍是
// shutdownGrace + jobsIdleGrace，所以 FPK 的停服等待窗口必须覆盖它（见
// fpk_launcher_test.go 的 TestFPKStopWaitCoversShutdownBudget）。
const (
	shutdownGrace       = 30 * time.Second
	backgroundStopGrace = 20 * time.Second
	jobsIdleGrace       = 20 * time.Second
)

// runServers 阻塞运行监听器，直到 ctx 结束（收到退出信号）或某个监听器报错，
// 返回进程退出码。拆成独立函数是为了让「优雅关闭」这条路径能进测试：
// main 里的信号订阅不可注入，而这里只依赖传入的 ctx。
func runServers(ctx context.Context, srv *http.Server, tcpLn net.Listener, gwSrv *http.Server, gwLn net.Listener, mgr *jobs.Manager) int {
	// 启动后外接盘/NAS 目录才挂载到位时，周期重试保留的 CUE 恢复清单。
	runCtx, stopRecovery := context.WithCancel(ctx)
	defer stopRecovery()
	recoveryDone := cue.StartRecoveryRetry(runCtx)
	errCh := make(chan error, 2)
	go func() {
		if err := srv.Serve(tcpLn); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	if gwSrv != nil {
		go func() {
			if err := gwSrv.Serve(gwLn); err != nil && err != http.ErrServerClosed {
				errCh <- err
			}
		}()
	}

	exitCode := 0
	select {
	case <-ctx.Done():
		store.Logf("INFO", "收到退出信号，正在优雅关闭（等待在途请求收尾）")
	case err := <-errCh:
		store.Logf("ERROR", "服务异常退出："+err.Error())
		exitCode = 1
	}

	// 先取消恢复重试并立即关闭 HTTP 监听（Shutdown 并行等待在途请求），同时
	// 限时停止会持续产生新任务的后台循环（目录监听/重扫、自动入库轮询）；
	// 之后再等已启动的任务落盘，并把尚未消费的待补扫目录留给下次启动。
	// 这样慢盘上的后台退出既不会让 HTTP 长时间继续接收新请求，也不会把停服
	// 拖过 FPK 的等待窗口。
	stopRecovery()
	shCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	httpDone := make(chan struct{})
	go func() {
		defer close(httpDone)
		shutdownHTTPServers(shCtx, gwSrv, srv)
	}()
	if mgr != nil {
		bgCtx, bgCancel := context.WithTimeout(context.Background(), backgroundStopGrace)
		stopped := mgr.StopBackgroundContext(bgCtx)
		bgCancel()
		if !stopped {
			store.Logf("WARN", "后台循环未在关闭等待上限内退出，继续收尾在途任务")
		}
	}
	<-httpDone
	// 恢复重试可能正执行一轮 RecoverPending，在 HTTP 关闭窗口内等它退出；
	// 超过窗口只告警，不额外拉长停服预算，清单会留待下次启动继续处理。
	select {
	case <-recoveryDone:
	case <-shCtx.Done():
		store.Logf("WARN", "CUE 恢复重试未在关闭等待上限内退出")
	}
	// 正常停止与监听器异常退出都要等在途写任务落盘，避免半截写入留给下次启动。
	waitJobsIdle(jobsIdleGrace, mgr)
	if err := jobs.PersistRescanPending(); err != nil {
		store.Logf("WARN", "保存待补扫目录失败: "+err.Error())
	}
	return exitCode
}

// shutdownHTTPServers 并行关闭多个 HTTP 服务：每个 Shutdown 先关监听再等在途
// 请求，串行调用时前一个的等待会拖住另一个监听从关闭。
func shutdownHTTPServers(ctx context.Context, servers ...*http.Server) {
	var wg sync.WaitGroup
	for _, s := range servers {
		if s == nil {
			continue
		}
		wg.Add(1)
		go func(s *http.Server) {
			defer wg.Done()
			_ = s.Shutdown(ctx)
		}(s)
	}
	wg.Wait()
}
