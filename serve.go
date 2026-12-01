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
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func startServers(port int, socketPath string) {
	h := handler()

	// 飞牛统一网关：只监听 target/app.sock，由飞牛校验登录态后转发。
	// 同一进程仍保留 TCP 端口，供应用中心端口检查和局域网直连使用。
	if socketPath != "" {
		if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
			fmt.Println("创建网关 Socket 目录失败：", err)
			os.Exit(1)
		}
		_ = os.Remove(socketPath)
		ln, err := net.Listen("unix", socketPath)
		if err != nil {
			fmt.Println("监听网关 Socket 失败：", err)
			os.Exit(1)
		}
		if err := os.Chmod(socketPath, 0o660); err != nil {
			logf("WARN", "设置网关 Socket 权限失败："+err.Error())
		}
		gwSrv := &http.Server{
			Handler:           withGatewayPrefix(h, gatewayPrefix),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      10 * time.Minute,
			IdleTimeout:       2 * time.Minute,
			MaxHeaderBytes:    1 << 20,
		}
		go func() {
			if err := gwSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
				logf("ERROR", "网关 Socket 服务退出："+err.Error())
			}
		}()
		fmt.Printf("MusicLibDoc %s gateway on unix:%s%s (data: %s)\n", VERSION, socketPath, gatewayPrefix, store.DataDir())
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", port),
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	fmt.Printf("MusicLibDoc %s listening on http://0.0.0.0:%d (data: %s)\n", VERSION, port, store.DataDir())
	log.Printf("ready")
	startAutoScrapeScheduler()
	startMusicWatcher()
	if err := srv.ListenAndServe(); err != nil {
		fmt.Println("服务退出：", err)
		os.Exit(1)
	}
}
