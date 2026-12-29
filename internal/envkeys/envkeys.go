// Package envkeys 集中定义运行环境变量名常量。
package envkeys

// 环境变量名的单一来源。生产代码和测试都从这里取，避免同一个变量名
// 在多处手写后拼错，或者改名时漏改。
const (
	// 飞牛 fnOS 注入。
	TrimPkgVar              = "TRIM_PKGVAR"
	TrimAPIToken            = "TRIM_API_TOKEN" // #nosec G101 -- 环境变量名，不是硬编码凭据
	TrimDataAccessiblePaths = "TRIM_DATA_ACCESSIBLE_PATHS"
	TrimServicePort         = "TRIM_SERVICE_PORT"

	// 通用/兼容启动参数。
	Port = "PORT"

	// 本应用自己的运行参数。
	MusicLibBind         = "MUSICLIB_BIND"
	MusicLibGOGC         = "MUSICLIB_GOGC"
	MusicLibMemLimit     = "MUSICLIB_MEM_LIMIT"
	MusicLibStore        = "MUSICLIB_STORE"
	MusicLibTagStageCopy = "MUSICLIB_TAG_STAGE_COPY"
	MusicLibScanPace     = "MUSICLIB_SCAN_PACE"
	// MusicLibPprof 仅设为 "1" 时挂载 /debug/pprof/，默认不注册路由。
	MusicLibPprof = "MUSICLIB_PPROF"

	// 部署相关的容量/缓存参数。默认值不变，只有显式设置环境变量时才覆盖。
	PlayCacheMaxMB       = "MUSICLIB_PLAYCACHE_MAX_MB"
	PlayCacheWatermarkMB = "MUSICLIB_PLAYCACHE_WATERMARK_MB"
	CoverThumbTTLDays    = "MUSICLIB_COVER_THUMB_TTL_DAYS"
	MusicLibFFmpeg       = "MUSICLIB_FFMPEG"
	MusicLibFFprobe      = "MUSICLIB_FFPROBE"

	// 测试/排障用的外部工具与样例路径。
	FFprobePath       = "FFPROBE_PATH"
	MLDRealSamples    = "MLD_REAL_SAMPLES"
	MLDErOfsDir       = "MLD_EROFS_DIR"
	DSDSampleDir      = "DSD_SAMPLE_DIR"
	MusicLibDocParity = "MUSICLIBDOC_PARITY"
	MLDCPUProfile     = "MLD_CPUPROF"
	MLDCPUProfileSecs = "MLD_CPUPROF_SECS"
)
