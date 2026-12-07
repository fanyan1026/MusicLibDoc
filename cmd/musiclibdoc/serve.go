package main

// HTTP 服务装配：网关 Unix Socket 与局域网 TCP 端口共用同一套 handler。
// 超时配置与旧版保持一致。

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func removeStaleSocket(path string) error {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("路径已存在且不是 Unix Socket，拒绝删除：%s", path)
	}
	return os.Remove(path)
}

func startServers(port int, bind, socketPath string) {
	// 官方授权路径：系统设置里授权给本应用的目录自动成为音乐目录候选。
	store.AdoptAuthorizedPaths()
	httpapi.LoadLoginState()
	h := httpapi.Handler(webFS)

	// 飞牛统一网关：只监听数据目录 app.sock，由飞牛校验登录态后转发。
	// 同一进程仍保留 TCP 端口，供应用中心端口检查和局域网直连使用。
	if socketPath != "" {
		if err := os.MkdirAll(filepath.Dir(socketPath), 0o750); err != nil {
			fmt.Println("创建网关 Socket 目录失败：", err)
			os.Exit(1)
		}
		if err := removeStaleSocket(socketPath); err != nil {
			fmt.Println("清理网关 Socket 失败：", err)
			os.Exit(1)
		}
		ln, err := net.Listen("unix", socketPath)
		if err != nil {
			fmt.Println("监听网关 Socket 失败：", err)
			os.Exit(1)
		}
		if err := os.Chmod(socketPath, 0o600); err != nil {
			_ = ln.Close()
			store.Logf("ERROR", "设置网关 Socket 权限失败，拒绝以默认权限继续监听："+err.Error())
			os.Exit(1)
		}
		gwSrv := &http.Server{
			Handler:           httpapi.WithGatewayPrefix(h, httpapi.GatewayPrefix),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      10 * time.Minute,
			IdleTimeout:       2 * time.Minute,
			MaxHeaderBytes:    1 << 20,
		}
		go func() {
			if err := gwSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
				store.Logf("ERROR", "网关 Socket 服务退出："+err.Error())
			}
		}()
		fmt.Printf("MusicLibDoc %s gateway on unix:%s%s (data: %s)\n", VERSION, socketPath, httpapi.GatewayPrefix, store.DataDir())
	}

	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	fmt.Printf("MusicLibDoc %s listening on http://%s (data: %s)\n", VERSION, addr, store.DataDir())
	log.Printf("ready")
	jobs.StartMusicWatcher()
	if err := srv.ListenAndServe(); err != nil {
		fmt.Println("服务退出：", err)
		// 日志是缓冲写的，退出前把最后几行刷出去，否则排障时看不到收尾原因。
		store.SyncLogs()
		os.Exit(1)
	}
}
