package main

// 乐库医生 MusicLibDoc 后端入口（静态二进制，不依赖 NAS 上的 python3）。
//
// 入口只做三件事：解析参数、执行一次性管理动作、装配并启动服务。
// 业务逻辑位于 internal/ 下各包。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"

	"bufio"
	"flag"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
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

// cliOptions 是启动参数解析后的结果：管理动作（改密码/改目录）与起服务共用。
type cliOptions struct {
	port      int
	bind      string
	socket    string
	dataDir   string
	resetAuth string
	addMusic  string
	setMusic  string
	username  string
	adminPass string
	resetSet  bool
	repairDB  bool
	serve     bool
	version   bool
}

func main() {
	tuneGC()
	startCPUProfile()
	o := parseCLI()
	if o.version {
		fmt.Println("MusicLibDoc", core.Version)
		return
	}
	prepareDataDir(o.dataDir)
	store.InitPaths()
	initDataDir()
	if err := secureLogFile(); err != nil {
		fmt.Println("WARN: 无法将启动日志权限设为 0600：", err)
	}
	startBackgroundGC()

	if !applyCLIActions(o) {
		return
	}
	store.Logf("INFO", fmt.Sprintf("乐库医生 %s（Go 静态二进制）启动，数据目录 %s", core.Version, store.DataDir()))
	if pw, created := store.EnsureInitialAuth(); created && pw != "" {
		store.Logf("INFO", "已创建内置管理员 admin，初始密码见 "+store.InitialPasswordPath()+`（首次登录后必须修改）`)
	}
	// 没有任何管理员凭据（例如 config 保存失败）时保证设置码文件存在，
	// 否则首设分支的 AUTH-01 校验永远没有码可比对，局域网内可被抢注。
	if err := store.EnsureSetupCode(); err != nil {
		store.Logf("WARN", "Failed to write setup code file: "+err.Error())
	}
	// 管理动作与首次启动的凭据/设置码初始化都完成后再开启长连接复用：
	// 不在这些可能触发建库/修复的启动路径上长期持有 SQLite 连接。
	store.EnableConnectionReuse()
	// 已上架飞牛应用中心，版本更新由应用中心负责，不再启动无效的后台轮询。
	// /api/update 仍保留只读兼容响应。
	// 入库账本维护（30 天归档、placed→scanned 自愈）放到后台每小时跑，
	// /api/intake/recent 保持只读，不被高频轮询触发写账本。
	go func() {
		// 常驻维护循环：panic 会终止整个进程。
		defer store.RecoverLog("入库维护", nil)
		backgroundIntakeMaintenance()
	}()
	// 写入事务留底文件不在启动时全库扫：那会把每块音乐盘挨个叫醒。
	// 扫描曲库时会顺手清超龄留底，写歌词时也会在同目录清一次；
	// 只有真正读写到的目录才会产生清理 IO。
	// 目录写权限不再在启动时预判全库：那会把每块磁盘挨个叫醒，大库还只能
	// 抽样 500 个目录。权限问题在任务真正读/写时暴露，并给出目录级的中文提示；
	// 想提前排查时由用户在设置页手动点「全库体检」。
	markListenPortSource(o.port)
	startServers(resolvePort(o.port), resolveBind(o.bind), o.socket)
}

// initDataDir 创建数据目录并尽量收紧权限；失败只告警，不阻断启动。
func initDataDir() {
	if err := store.EnsureDataDir(); err != nil {
		fmt.Println("WARN: 初始化数据目录权限失败（继续启动）：", err)
	}
}

// markListenPortSource 把显式 --port 的覆盖语义传给 httpapi：--port 优先于
// DataDir()/port 文件，界面不能把 port 文件旧值当作“重启后生效”。
func markListenPortSource(port int) {
	httpapi.SetListenPortCLIOverride(port > 0)
}

// parseCLI 解析命令行参数并做范围校验；管理员密码可从 stdin 读，避免出现在 argv。
func parseCLI() *cliOptions {
	port := flag.Int("port", 0, fmt.Sprintf("监听端口（优先于 port 文件与 %s、%s；未传时依次读 port 文件、环境变量或 %d）", envkeys.TrimServicePort, envkeys.Port, httpapi.DefaultListenPort))
	bind := flag.String("bind", "", "监听地址（默认 127.0.0.1；如需局域网直连可传 0.0.0.0）")
	socket := flag.String("socket", "", "飞牛统一网关的 Unix Socket 路径（例如 $TRIM_PKGVAR/app.sock）")
	dataDir := flag.String("data-dir", "", "数据目录（默认 TRIM_PKGVAR 或可执行文件旁的 data）")
	resetAuth := flag.String("reset-auth", "", "重置登录：--reset-auth 新密码（留空则关闭密码）")
	addMusic := flag.String("add-music-dir", "", "追加音乐目录（换行或分号分隔，安装/配置向导用）")
	setMusic := flag.String("set-music-dirs", "", "覆盖音乐目录（换行或分号分隔，配置向导用）")
	username := flag.String("set-username", "", "安装向导：设置管理员账号")
	password := flag.String("set-password", "", "安装向导：设置管理员密码（至少 8 位；仅供兼容，安装脚本请用 stdin）")
	passwordStdin := flag.Bool("set-password-stdin", false, "安装向导：从标准输入读取管理员密码，避免明文出现在命令行")
	version := flag.Bool("version", false, "打印版本号")
	repairDB := flag.Bool("repair-db", false, "备份当前曲库数据库并清理损坏记录（坏行）")
	serve := flag.Bool("serve", false, "完成管理动作后继续前台起服务")
	flag.Parse()

	if *port < 0 || (*port > 0 && !core.ValidPort(*port)) {
		fmt.Println("监听端口范围必须是 1-65535")
		os.Exit(1)
	}
	adminPass := *password
	if *passwordStdin {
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
	if (hasFlag("set-password") || *passwordStdin) && adminPass == "" {
		fmt.Println("管理员密码不能为空；如需清除密码请使用 --reset-auth")
		os.Exit(1)
	}
	return &cliOptions{
		port: *port, bind: *bind, socket: *socket, dataDir: *dataDir,
		resetAuth: *resetAuth, addMusic: *addMusic, setMusic: *setMusic,
		username: *username, adminPass: adminPass,
		resetSet: hasFlag("reset-auth"),
		repairDB: *repairDB,
		serve:    *serve, version: *version,
	}
}

// prepareDataDir 让 --data-dir 生效：建目录并覆盖 TRIM_PKGVAR。
func prepareDataDir(dir string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		fmt.Println("创建数据目录失败：", err)
		os.Exit(1)
	}
	if err := os.Setenv("TRIM_PKGVAR", dir); err != nil {
		fmt.Println("设置数据目录环境变量失败：", err)
		os.Exit(1)
	}
}

// startBackgroundGC 缓存 GC 不挡监听：启动时先让服务可用，几秒后再清缓存。
func startBackgroundGC() {
	// 缩略图 GC 用启动时刻做截止，只删启动前留下的旧版缩略图，避免误删
	// 服务启动后刚生成的 v3 缩略图。
	startupAt := time.Now()
	go func() {
		time.Sleep(3 * time.Second)
		media.ThumbGCBefore(startupAt)
		httpapi.PlayCacheGC()
	}()
	// 封面缓存（内容寻址）延迟 3 分钟做一次容量回收，错开首屏与启动扫描；
	// 只删「曲库无引用且长期未访问」的旧图，不碰专辑目录里的封面文件。
	// 避开启动阶段正在跑的扫描/整理：让这些任务先把新封面落进曲库引用，
	// 否则 GC 会把它们当成无引用删掉（与 ScanLibraryIn 提前 GC 同类竞态）。
	go func() {
		time.Sleep(3 * time.Minute)
		// 自动 GC 不占任务槽位：任务一开始扫描槽位即被占用，GC 检测到后
		// 每个删除动作前都会收手，用户点扫描不会再被拒绝；没清完的留给下一轮。
		coverlib.MaybeCoverStoreGC(jobs.ScanSlotHeld)
	}()
}

// backgroundIntakeMaintenance 启动后跑一次，之后每小时维护入库账本。
// 首次延迟 30 秒，避开启动阶段的扫描/整理高峰。
func backgroundIntakeMaintenance() {
	svc := app.New()
	time.Sleep(30 * time.Second)
	svc.Intake.Maintenance()
	for range time.NewTicker(time.Hour).C {
		svc.Intake.Maintenance()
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

const defaultBind = "127.0.0.1"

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
	if core.ValidPort(port) {
		return port
	}
	if port != 0 {
		fmt.Println("WARN: 命令行端口超出 1-65535，将使用默认端口")
		return httpapi.DefaultListenPort
	}
	// 与 /api/config、首设流程共用同一份已保存端口口径：首次设置/设置页写入的
	// port 文件在下次启动时就生效，避免只在 FPK 启动脚本里生效、独立启动却一直
	// 提示“重启后生效”却始终不切换。
	if p, ok := httpapi.SavedListenPort(); ok {
		return p
	}
	for _, name := range []string{envkeys.TrimServicePort, envkeys.Port} {
		v := strings.TrimSpace(os.Getenv(name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err == nil && core.ValidPort(n) {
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
