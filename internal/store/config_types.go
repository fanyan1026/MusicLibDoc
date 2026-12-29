package store

// 类型化配置快照：只读读取配置时不再为单个字段深拷贝整份 map。
// 配置 schema 的唯一类型化视图在这里；原始 map 仅作为兼容序列化边界保留，
// 字段值与 LoadConfig() 当前返回的配置保持同源。
//
// 约定：
//   - 调用方只读 Config，不修改其切片/映射字段；
//   - 准备修改配置仍走 LoadConfig() 的副本与现有保存/补丁流程；
//   - 未知配置键由底层原始快照保留，不影响读写往返。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// Config 是当前配置的不可变类型化快照。
type Config struct {
	MusicDirs              []string
	AllowedSymlinkDirs     []string
	Providers              map[string]bool
	Cookies                map[string]string
	ArtistAliases          []string
	ArtistAliasSeed        bool
	Net                    NetConfig
	LRCLib                 LRCLibConfig
	MinMatchScore          int
	SkipHidden             bool
	ScanWorkers            int
	ScanPace               string
	ExcludeDirs            []string
	RenameAudioWithLRC     bool
	VerifySkipInstrumental bool
	WriteInstrumentalLRC   bool
	TagWrite               bool
	Username               string
	GatewayAdmins          []string
	TrustedProxies         []string
	AccessToken            string
	AccessTokenHash        string
	MustChangePassword     bool
	MusicDirsUserSet       bool
	SetupCodeHash          string
	Jobs                   JobsConfig
	AutoScrape             AutoScrapeConfig
	Watch                  WatchConfig
	Organize               OrganizeConfig
	Notify                 NotifyConfig
	CoverCacheMaxMB        int

	raw Obj
}

// NetConfig 是网络偏好配置。
type NetConfig struct {
	PreferIPv4 bool
	Proxy      string
}

// LRCLibConfig 是 LRCLib 接口配置。
type LRCLibConfig struct {
	Contact string
	AppID   string
}

// JobsConfig 是任务队列配置。
type JobsConfig struct {
	MaxParallel int
}

// AutoScrapeConfig 是自动刮削状态与批次配置。
type AutoScrapeConfig struct {
	Enabled          bool
	MaxBatch         int
	LastRun          int64
	LastStatus       string
	LastSummary      string
	LastSummaryParts []interface{}
}

// WatchConfig 是目录监听配置。
type WatchConfig struct {
	Enabled         bool
	DebounceSeconds int
}

// OrganizeConfig 是自动整理配置。
type OrganizeConfig struct {
	Inbox              string
	Root               string
	Template           string
	Overwrite          string
	Style              string
	Categories         []OrganizeCategory
	DeleteSource       bool
	AutoIngest         bool
	AutoIngestDelay    int
	VerifyIntegrity    bool
	VerifyIntegritySet bool
	FFmpegPath         string
	FFprobePath        string
	LedgerBatch        int
	ReuseAlbumDir      bool
	Regions            RegionConfig
}

// OrganizeCategory 是整理分类规则。
type OrganizeCategory struct {
	Dir      string
	Keywords []string
	CJK      string
	Script   string
}

// RegionConfig 是歌手地区归类配置。
type RegionConfig struct {
	Enabled     bool
	Map         map[string]string
	MapExplicit bool
	Dirs        map[string]string
	Manual      map[string]string
	Default     string
	Skip        []string
	Split       RegionSplitConfig
}

// RegionSplitConfig 是地区细分层配置。
type RegionSplitConfig struct {
	Mode   string
	Male   string
	Female string
	Group  string
}

// NotifyConfig 是通知通道配置。
type NotifyConfig struct {
	EmailEnabled bool
	EmailHost    string
	EmailPort    int
	EmailTLS     bool
	EmailUser    string
	EmailPass    string
	EmailFrom    string
	EmailTo      string
	WeComEnabled bool
	WeComWebhook string
	OnDownload   bool
	OnAuto       bool
	OnError      bool
	OnIngest     bool
}

// ConfigFromObj 把已合并默认值的配置对象解析为类型化快照。
// 这是配置 map 进入类型化模型的有意边界，未知键仍保留在原始快照中。
//
// typed-boundary: 配置原始 map 与类型化快照的转换边界
func ConfigFromObj(cfg Obj) *Config {
	if cfg == nil {
		return &Config{}
	}
	c := &Config{
		MusicDirs:              core.ParseStringList(cfg["music_dirs"]),
		AllowedSymlinkDirs:     core.ParseStringList(cfg["allowed_symlink_dirs"]),
		Providers:              parseConfigBoolMap(cfg["providers"]),
		Cookies:                parseConfigStringMap(cfg["cookies"]),
		ArtistAliases:          core.ParseStringList(cfg["artist_aliases"]),
		ArtistAliasSeed:        core.Truthy(cfg["artist_alias_seed"]),
		Net:                    parseNetConfig(cfg["net"]),
		LRCLib:                 parseLRCLibConfig(cfg["lrclib"]),
		MinMatchScore:          int(core.NumOr(cfg["min_match_score"], 0)),
		SkipHidden:             core.Truthy(cfg["skip_hidden"]),
		ScanWorkers:            int(core.NumOr(cfg["scan_workers"], 0)),
		ScanPace:               core.Str(cfg["scan_pace"]),
		ExcludeDirs:            core.ParseStringList(cfg["exclude_dirs"]),
		RenameAudioWithLRC:     core.Truthy(cfg["rename_audio_with_lrc"]),
		VerifySkipInstrumental: core.Truthy(cfg["verify_skip_instrumental"]),
		WriteInstrumentalLRC:   core.Truthy(cfg["write_instrumental_lrc"]),
		TagWrite:               core.Truthy(cfg["tag_write"]),
		Username:               core.Str(cfg["username"]),
		GatewayAdmins:          core.ParseStringList(cfg["gateway_admins"]),
		TrustedProxies:         core.ParseStringList(cfg["trusted_proxies"]),
		AccessToken:            core.Str(cfg["access_token"]),
		AccessTokenHash:        core.Str(cfg["access_token_hash"]),
		MustChangePassword:     core.Truthy(cfg["must_change_password"]),
		MusicDirsUserSet:       core.Truthy(cfg["music_dirs_user_set"]),
		SetupCodeHash:          core.Str(cfg["setup_code_hash"]),
		Jobs:                   parseJobsConfig(cfg["jobs"]),
		AutoScrape:             parseAutoScrapeConfig(cfg["auto_scrape"]),
		Watch:                  parseWatchConfig(cfg["watch"]),
		Organize:               parseOrganizeConfig(cfg["organize"]),
		Notify:                 parseNotifyConfig(cfg["notify"]),
		CoverCacheMaxMB:        int(core.NumOr(cfg["cover_cache_max_mb"], 0)),
		raw:                    cfg,
	}
	return c
}

func parseNetConfig(v interface{}) NetConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return NetConfig{}
	}
	return NetConfig{
		PreferIPv4: configBoolOr(m["prefer_ipv4"], false),
		Proxy:      core.Str(m["proxy"]),
	}
}

func parseLRCLibConfig(v interface{}) LRCLibConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return LRCLibConfig{}
	}
	return LRCLibConfig{Contact: core.Str(m["contact"]), AppID: core.Str(m["app_id"])}
}

func parseJobsConfig(v interface{}) JobsConfig {
	m, _ := v.(map[string]any)
	return JobsConfig{MaxParallel: int(core.NumOr(m["max_parallel"], 0))}
}

func parseAutoScrapeConfig(v interface{}) AutoScrapeConfig {
	m, _ := v.(map[string]any)
	out := AutoScrapeConfig{
		Enabled:     core.Truthy(m["enabled"]),
		MaxBatch:    int(core.NumOr(m["max_batch"], 0)),
		LastRun:     int64(core.NumOr(m["last_run"], 0)),
		LastStatus:  core.Str(m["last_status"]),
		LastSummary: core.Str(m["last_summary"]),
	}
	if list, ok := m["last_summary_parts"].([]interface{}); ok && len(list) > 0 {
		out.LastSummaryParts = append([]interface{}(nil), list...)
	}
	return out
}

func parseWatchConfig(v interface{}) WatchConfig {
	m, _ := v.(map[string]any)
	return WatchConfig{
		Enabled:         core.Truthy(m["enabled"]),
		DebounceSeconds: int(core.NumOr(m["debounce_seconds"], 0)),
	}
}

func parseOrganizeConfig(v interface{}) OrganizeConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return OrganizeConfig{}
	}
	verify, verifySet := m["verify_integrity"].(bool)
	out := OrganizeConfig{
		Inbox:              core.Str(m["inbox"]),
		Root:               core.Str(m["root"]),
		Template:           core.Str(m["template"]),
		Overwrite:          core.Str(m["overwrite"]),
		Style:              core.Str(m["style"]),
		DeleteSource:       core.Truthy(m["delete_source"]),
		AutoIngest:         core.Truthy(m["auto_ingest"]),
		AutoIngestDelay:    int(core.NumOr(m["auto_ingest_delay"], 0)),
		VerifyIntegrity:    verify,
		VerifyIntegritySet: verifySet,
		FFmpegPath:         core.Str(m["ffmpeg_path"]),
		FFprobePath:        core.Str(m["ffprobe_path"]),
		LedgerBatch:        int(core.NumOr(m["ledger_batch"], 0)),
		ReuseAlbumDir:      configBoolOr(m["reuse_album_dir"], false),
		Categories:         parseOrganizeCategories(m["categories"]),
		Regions:            parseRegionConfig(m["regions"]),
	}
	return out
}

func parseOrganizeCategories(v interface{}) []OrganizeCategory {
	list := core.AsList(v)
	if len(list) == 0 {
		return nil
	}
	out := make([]OrganizeCategory, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		out = append(out, OrganizeCategory{
			Dir:      core.Str(m["dir"]),
			Keywords: core.ParseStringList(m["keywords"]),
			CJK:      core.Str(m["cjk"]),
			Script:   core.Str(m["script"]),
		})
	}
	return out
}

func parseRegionConfig(v interface{}) RegionConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return RegionConfig{}
	}
	out := RegionConfig{
		Enabled:     configBoolOr(m["enabled"], false),
		Map:         parseConfigStringMap(m["map"]),
		MapExplicit: core.Truthy(m["map_explicit"]),
		Dirs:        parseConfigStringMap(m["dirs"]),
		Manual:      parseConfigStringMap(m["manual"]),
		Default:     core.Str(m["default"]),
		Skip:        core.ParseStringList(m["skip"]),
	}
	if split, _ := m["split"].(map[string]any); split != nil {
		out.Split = RegionSplitConfig{
			Mode:   core.Str(split["mode"]),
			Male:   core.Str(split["male"]),
			Female: core.Str(split["female"]),
			Group:  core.Str(split["group"]),
		}
	}
	return out
}

func parseNotifyConfig(v interface{}) NotifyConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return NotifyConfig{}
	}
	return NotifyConfig{
		EmailEnabled: core.Truthy(m["email_enabled"]),
		EmailHost:    core.Str(m["email_host"]),
		EmailPort:    int(core.NumOr(m["email_port"], 0)),
		EmailTLS:     configBoolOr(m["email_tls"], false),
		EmailUser:    core.Str(m["email_user"]),
		EmailPass:    core.Str(m["email_pass"]),
		EmailFrom:    core.Str(m["email_from"]),
		EmailTo:      core.Str(m["email_to"]),
		WeComEnabled: core.Truthy(m["wecom_enabled"]),
		WeComWebhook: core.Str(m["wecom_webhook"]),
		OnDownload:   core.Truthy(m["on_download"]),
		OnAuto:       core.Truthy(m["on_auto"]),
		OnError:      core.Truthy(m["on_error"]),
		OnIngest:     core.Truthy(m["on_ingest"]),
	}
}

func configBoolOr(v interface{}, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func parseConfigBoolMap(v interface{}) map[string]bool {
	src, _ := v.(map[string]any)
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]bool, len(src))
	for k, item := range src {
		out[k] = core.Truthy(item)
	}
	return out
}

func parseConfigStringMap(v interface{}) map[string]string {
	src, _ := v.(map[string]any)
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, item := range src {
		out[k] = core.Str(item)
	}
	return out
}

// SnapshotObj 返回当前快照对应的完整配置副本（包含未建模的未知键）。
// 仅用于兼容旧 map 边界的调用方，不修改配置本身。
//
// typed-boundary: 配置快照回退到兼容 map 的序列化边界
func (c *Config) SnapshotObj() Obj {
	if c == nil {
		return nil
	}
	return core.CloneObj(c.raw)
}

// MusicRoots 返回去掉空白项后的曲库根目录副本，语义与 store.MusicDirs 一致。
func (c *Config) MusicRoots() []string {
	if c == nil || len(c.MusicDirs) == 0 {
		return nil
	}
	var out []string
	for _, d := range c.MusicDirs {
		d = strings.TrimSpace(d)
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

// RootPolicyForRoots 用快照里的软链白名单为调用方指定的根集合编译策略。
// 待整理目录、CUE、撤销源目录等根集合可能比 music_dirs 更宽，白名单必须
// 跟随同一份配置快照，不能回退到全局当前值。
func (c *Config) RootPolicyForRoots(musicDirs []string) *RootPolicy {
	if c == nil {
		return NewRootPolicy(musicDirs)
	}
	return NewRootPolicyWithSymlinks(musicDirs, c.AllowedSymlinkDirs)
}

// LoadConfigSnapshot 返回当前配置的只读类型化快照。
// 命中配置缓存时零深拷贝；缓存不可用时回退到 LoadConfig 后重新获取。
func LoadConfigSnapshot() *Config {
	if c, ok := cachedTypedConfig(); ok {
		return c
	}
	cfg := LoadConfig()
	if c, ok := cachedTypedConfig(); ok {
		return c
	}
	return ConfigFromObj(cfg)
}
