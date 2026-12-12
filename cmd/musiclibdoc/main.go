package main

// 乐库医生 MusicLibDoc · Go 版后端（静态二进制，不依赖 NAS 上的 python3）
//
// 入口只做三件事：解析参数、执行一次性管理动作、装配并启动服务。
// 业务逻辑分别位于 internal/core（纯算法）、internal/store（状态与持久化）、
// internal/provider（外部歌词源）以及本包的任务/扫描/HTTP 适配器。

import (
	"bufio"
	"flag"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// tuneGC 降低堆目标：Go 默认在堆涨到存活对象的 2 倍才 GC，对曲库这种
// 「常驻大 map + 短命视图」的负载偏浪费，实测空闲也会停在 700MB 上下。
// 默认 GOGC=50；可用环境变量覆盖，MUSICLIB_MEM_LIMIT 设置软上限（0/未设为不启用）。
func tuneGC() {
	percent := 50
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(envkeys.MusicLibGOGC))); err == nil && v > 0 {
		percent = v
	}
	debug.SetGCPercent(percent)

	if v, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(envkeys.MusicLibMemLimit)), 10, 64); err == nil && v > 0 {
		debug.SetMemoryLimit(v << 20) // 环境变量单位为 MiB
	}
}

func main() {
	tuneGC()
	port := flag.Int("port", 0, fmt.Sprintf("监听端口（默认读环境变量 %s、%s 或 %d）", envkeys.TrimServicePort, envkeys.Port, httpapi.DefaultListenPort))
	bind := flag.String("bind", "", "监听地址（默认 0.0.0.0；私有 root 包由 cmd/main 传 127.0.0.1）")
	socketPath := flag.String("socket", "", "飞牛统一网关的 Unix Socket 路径（例如 $TRIM_PKGVAR/app.sock）")
	dataDirFlag := flag.String("data-dir", "", "数据目录（默认 TRIM_PKGVAR 或可执行文件旁的 data）")
	resetAuth := flag.String("reset-auth", "", "重置登录：--reset-auth 新密码（留空则关闭密码）")
	addMusicDir := flag.String("add-music-dir", "", "追加音乐目录（换行或分号分隔，安装/配置向导用）")
	setMusicDirs := flag.String("set-music-dirs", "", "覆盖音乐目录（换行或分号分隔，配置向导用）")
	setUsername := flag.String("set-username", "", "安装向导：设置管理员账号")
	setPasswordFlag := flag.String("set-password", "", "安装向导：设置管理员密码（至少 4 位；仅供兼容，安装脚本请用 stdin）")
	setPasswordStdin := flag.Bool("set-password-stdin", false, "安装向导：从标准输入读取管理员密码，避免明文出现在命令行")
	showVersion := flag.Bool("version", false, "打印版本号")
	serve := flag.Bool("serve", false, "完成管理动作后继续前台起服务")
	flag.Parse()
	if *port < 0 || *port > 65535 {
		fmt.Println("监听端口范围必须是 1-65535")
		os.Exit(1)
	}

	adminPass := *setPasswordFlag
	if *setPasswordStdin {
		// 安装脚本通过管道传密码，进程 argv 里不再出现明文，同机其他用户
		// 无法用 ps / /proc/<pid>/cmdline 读到管理员密码。
		r := bufio.NewReader(os.Stdin)
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			fmt.Println("读取密码失败：", err)
			os.Exit(1)
		}
		adminPass = strings.TrimRight(line, "\r\n")
	}

	if (hasFlag("set-password") || *setPasswordStdin) && adminPass == "" {
		fmt.Println("管理员密码不能为空；如需清除密码请使用 --reset-auth")
		os.Exit(1)
	}
	if *showVersion {
		fmt.Println("MusicLibDoc", VERSION)
		return
	}
	if *dataDirFlag != "" {
		if err := os.MkdirAll(*dataDirFlag, 0o750); err != nil {
			fmt.Println("创建数据目录失败：", err)
			os.Exit(1)
		}
		if err := os.Setenv("TRIM_PKGVAR", *dataDirFlag); err != nil {
			fmt.Println("设置数据目录环境变量失败：", err)
			os.Exit(1)
		}
	}
	store.InitPaths()
	if err := secureLogFile(); err != nil {
		fmt.Println("WARN: 无法将启动日志权限设为 0600：", err)
	}
	// 缩略图算法/尺寸版本变化时清掉上一版留下的 hex 命名缩略图，
	// embedded-*.jpg 等内嵌封面文件不受影响。
	media.ThumbGC()
	// 启动时对试听缓存做一次懒清理：上限 500MB，LRU 回收至 350MB 以下。
	httpapi.PlayCacheGC()
	// 封面缓存（内容寻址）延迟 3 分钟做一次容量回收，错开首屏与启动扫描；
	// 只删「曲库无引用且长期未访问」的旧图，不碰专辑目录里的封面文件。
	// 避开启动阶段正在跑的扫描/整理：让这些任务先把新封面落进曲库引用，
	// 否则 GC 会把它们当成无引用删掉（与 ScanLibraryIn 提前 GC 同类竞态）。
	go func() {
		time.Sleep(3 * time.Minute)
		// 自动 GC 不占任务槽位：任务一开始 ScanJobBusy 就为真，GC 检测到后
		// 每个删除动作前都会收手，用户点扫描不会再被拒绝；没清完的留给下一轮。
		scan.MaybeCoverStoreGC(func() bool { return jobs.ScanJobBusy.Load() })
	}()

	if !applyMusicDirFlags(*addMusicDir, *setMusicDirs, *serve) {
		return
	}
	if !applyAdminFlags(*setUsername, adminPass, *serve) {
		return
	}
	if !applyResetAuth(*resetAuth, hasFlag("reset-auth"), *serve) {
		return
	}

	store.Logf("INFO", fmt.Sprintf("乐库医生 %s（Go 静态二进制）启动，数据目录 %s", VERSION, store.DataDir()))
	if pw, created := store.EnsureInitialAuth(); created && pw != "" {
		store.Logf("INFO", "已创建内置管理员 admin，初始密码见 "+store.InitialPasswordPath()+`（首次登录后必须修改）`)
	}
	// 版本更新后台探测：10 秒后首次探一次，之后每 6 小时一次。失败静默降级，
	// 前端刷新时也会通过 /api/update 按需触发强制检查。
	go backgroundUpdateChecker()
	// 入库账本维护（30 天归档、placed→scanned 自愈）放到后台每小时跑，
	// /api/intake/recent 保持只读，不被高频轮询触发写账本。
	go backgroundIntakeMaintenance()
	// 写入事务的留底文件正常秒级就删掉；进程被杀才会留下 .mltx- 残骸。
	// 启动后在后台扫一遍，只删超过 1 小时的，不会碰正在写的那份。
	go sweepStaleTxFiles()
	// 目录写权限不再在启动时预判全库：那会把每块磁盘挨个叫醒，大库还只能
	// 抽样 500 个目录。权限问题在任务真正读/写时暴露，并给出目录级的中文提示；
	// 想提前排查时由用户在设置页手动点「全库体检」。
	startServers(resolvePort(*port), resolveBind(*bind), *socketPath)
}

// sweepStaleTxFiles 清理音乐目录里崩溃遗留的写入留底文件。
// 放在后台跑：整库走目录树可能耗时，不能挡住服务监听；删不掉只记日志。
func sweepStaleTxFiles() {
	cfg := store.LoadConfig()
	dirs := store.MusicDirs(cfg)
	if len(dirs) == 0 {
		return
	}
	n, err := store.SweepStaleTxFiles(dirs, store.TxSweepMaxAge, store.ExcludeDirs(cfg))
	if n > 0 {
		store.Logf("INFO", fmt.Sprintf("已清理 %d 个写入事务残留文件（.mltx-）", n))
	}
	if err != nil {
		store.Logf("WARN", "清理写入事务残留时出错："+err.Error())
	}
}

func backgroundUpdateChecker() {
	time.Sleep(10 * time.Second)
	httpapi.CheckUpdate(false)
	for range time.NewTicker(6 * time.Hour).C {
		httpapi.CheckUpdate(false)
	}
}

// backgroundIntakeMaintenance 启动后跑一次，之后每小时维护入库账本。
// 首次延迟 30 秒，避开启动阶段的扫描/整理高峰。
func backgroundIntakeMaintenance() {
	time.Sleep(30 * time.Second)
	httpapi.IntakeMaintenance()
	for range time.NewTicker(time.Hour).C {
		httpapi.IntakeMaintenance()
	}
}

func secureLogFile() error {
	f, err := os.OpenFile(store.LogFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chmod(0o600)
}

const defaultBind = "0.0.0.0"

func resolveBind(bind string) string {
	bind = strings.TrimSpace(bind)
	if bind == "" {
		bind = strings.TrimSpace(os.Getenv(envkeys.MusicLibBind))
	}
	if bind == "" {
		return defaultBind
	}
	return bind
}

func resolvePort(port int) int {
	if port > 0 && port <= 65535 {
		return port
	}
	if port != 0 {
		fmt.Println("WARN: 命令行端口超出 1-65535，将使用默认端口")
		return httpapi.DefaultListenPort
	}
	for _, name := range []string{envkeys.TrimServicePort, envkeys.Port} {
		v := strings.TrimSpace(os.Getenv(name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err == nil && n >= 1 && n <= 65535 {
			return n
		}
		fmt.Printf("WARN: %s 无法解析为有效端口，将尝试下一项配置\n", name)
	}
	return httpapi.DefaultListenPort
}

func hasFlag(name string) bool {
	for _, a := range os.Args[1:] {
		for _, prefix := range []string{"--" + name, "-" + name} {
			if a == prefix || strings.HasPrefix(a, prefix+"=") {
				return true
			}
		}
	}
	return false
}

func toAnySlice(list []string) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, s := range list {
		out = append(out, s)
	}
	return out
}
