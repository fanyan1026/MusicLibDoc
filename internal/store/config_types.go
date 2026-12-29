package store

// 类型化只读快照：只读路径不再为单个字段深拷贝整份配置 map。
// 它是配置 schema 的唯一类型化视图：默认值与范围钳制只在 ConfigFromObj
// 落地一次，organize/notify 等领域配置直接消费这里的生效值，不再各自补
// 默认值或重复钳制。
//
// 约定：
//   - 调用方只读 Config，不修改其切片/映射字段；
//   - 准备修改配置仍走 LoadConfig() 的副本与现有保存/补丁流程；
//   - 未知配置键由底层原始快照保留，不影响读写往返。

import (
	"strconv"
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

// NetConfig 是网络偏好配置；PreferIPv4 已是应用 schema 默认值后的生效值。
type NetConfig struct {
	PreferIPv4 bool
	Proxy      string
}

// LRCLibConfig 是 LRCLib 接口配置。Enabled/EnabledSet 保留旧版
// lrclib.enabled 开关的显式值，存在时优先于 providers.lrclib。
type LRCLibConfig struct {
	Contact    string
	AppID      string
	Enabled    bool
	EnabledSet bool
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

// ClonedLastSummaryParts 返回逐段摘要的深拷贝：调用方需要序列化或修改时
// 不能共享配置快照里的容器。
func (a AutoScrapeConfig) ClonedLastSummaryParts() []interface{} {
	if len(a.LastSummaryParts) == 0 {
		return nil
	}
	cp := core.CloneObj(Obj{"items": a.LastSummaryParts})
	out, _ := cp["items"].([]interface{})
	return out
}

// WatchConfig 是目录监听配置；DebounceSeconds 为已按 schema 默认值和边界
// 钳制后的生效秒数。
type WatchConfig struct {
	Enabled         bool
	DebounceSeconds int
}

// OrganizeConfig 是自动整理配置；数值/布尔字段均为已应用 schema 默认值
// 和范围钳制后的生效值，Configured 仅表示原始配置里存在 organize 段。
type OrganizeConfig struct {
	Configured      bool
	Inbox           string
	Root            string
	Template        string
	Overwrite       string
	Style           string
	Categories      []OrganizeCategory
	DeleteSource    bool
	AutoIngest      bool
	AutoIngestDelay int
	VerifyIntegrity bool
	FFmpegPath      string
	FFprobePath     string
	LedgerBatch     int
	ReuseAlbumDir   bool
	Regions         RegionConfig
}

// OrganizeCategory 是整理分类规则（已按领域解析口径裁剪）。
type OrganizeCategory struct {
	Dir      string
	Keywords []string
	CJK      bool
	Script   string
}

// RegionConfig 是歌手地区归类配置；Enabled 与 Split.Mode 均为生效值。
type RegionConfig struct {
	Enabled bool
	Map     map[string]string
	Dirs    map[string]string
	Manual  map[string]string
	Default string
	Skip    []string
	Split   RegionSplitConfig
}

// RegionSplitConfig 是地区细分层配置；Mode 已按 mode 优先、旧 enabled
// 兼容语义解析为 auto/on/off，Male/Female/Group 已补默认值。
type RegionSplitConfig struct {
	Mode   string
	Male   string
	Female string
	Group  string
}

// NotifyConfig 是通知通道配置；EmailPort/EmailTLS 已是生效值，Present 表示
// 原始配置里存在 notify 段。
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
	Present      bool
}

// ConfigFromObj 把已合并默认值的配置对象解析为类型化快照。
// 这是配置 map 进入类型化模型的有意边界，未知键仍保留在原始快照中。
//
// typed-boundary: 配置原始 map 与类型化快照的转换边界
func ConfigFromObj(cfg Obj) *Config {
	raw := cfg
	if cfg == nil {
		cfg = Obj{}
	}
	c := &Config{
		MusicDirs:              core.ParseStringList(cfg["music_dirs"]),
		AllowedSymlinkDirs:     core.ParseStringList(cfg["allowed_symlink_dirs"]),
		Providers:              parseConfigBoolMap(cfg["providers"]),
		Cookies:                parseConfigStringMap(cfg["cookies"]),
		ArtistAliases:          core.ParseStringList(cfg["artist_aliases"]),
		ArtistAliasSeed:        configBoolOr(cfg["artist_alias_seed"], true),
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
		raw:                    raw,
	}
	return c
}

func parseNetConfig(v interface{}) NetConfig {
	m, _ := v.(map[string]any)
	return NetConfig{
		PreferIPv4: configBoolOr(m["prefer_ipv4"], DefaultPreferIPv4),
		Proxy:      strings.TrimSpace(core.Str(m["proxy"])),
	}
}

func parseLRCLibConfig(v interface{}) LRCLibConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return LRCLibConfig{}
	}
	out := LRCLibConfig{Contact: core.Str(m["contact"]), AppID: core.Str(m["app_id"])}
	if enabled, ok := m["enabled"].(bool); ok {
		out.Enabled, out.EnabledSet = enabled, true
	}
	return out
}

func parseJobsConfig(v interface{}) JobsConfig {
	m, _ := v.(map[string]any)
	// 与默认配置一致：缺失或非数字回退 3；显式写 0 仍保留 0，交给消费方做范围钳制。
	return JobsConfig{MaxParallel: int(core.NumOr(m["max_parallel"], 3))}
}

func parseAutoScrapeConfig(v interface{}) AutoScrapeConfig {
	m, _ := v.(map[string]any)
	out := AutoScrapeConfig{
		Enabled:     core.Truthy(m["enabled"]),
		MaxBatch:    int(core.NumOr(m["max_batch"], 200)),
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
	sec := int(core.NumOr(m["debounce_seconds"], float64(DefaultWatchDebounceSeconds)))
	if sec < MinWatchDebounceSeconds {
		sec = MinWatchDebounceSeconds
	}
	if sec > MaxWatchDebounceSeconds {
		sec = MaxWatchDebounceSeconds
	}
	return WatchConfig{
		Enabled:         core.Truthy(m["enabled"]),
		DebounceSeconds: sec,
	}
}

func parseOrganizeConfig(v interface{}) OrganizeConfig {
	m, _ := v.(map[string]any)
	delay := int(core.NumOr(m["auto_ingest_delay"], float64(DefaultAutoIngestDelaySec)))
	if delay < MinAutoIngestDelaySec {
		delay = MinAutoIngestDelaySec
	}
	if delay > MaxAutoIngestDelaySec {
		delay = MaxAutoIngestDelaySec
	}
	out := OrganizeConfig{
		Configured:      len(m) > 0,
		Inbox:           strings.TrimSpace(core.Str(m["inbox"])),
		Root:            strings.TrimSpace(core.Str(m["root"])),
		Template:        strings.TrimSpace(core.Str(m["template"])),
		Overwrite:       strings.ToLower(strings.TrimSpace(core.Str(m["overwrite"]))),
		Style:           core.Str(m["style"]),
		DeleteSource:    core.Truthy(m["delete_source"]),
		AutoIngest:      core.Truthy(m["auto_ingest"]),
		AutoIngestDelay: delay,
		VerifyIntegrity: configBoolOr(m["verify_integrity"], DefaultVerifyIntegrity),
		FFmpegPath:      strings.TrimSpace(core.Str(m["ffmpeg_path"])),
		FFprobePath:     strings.TrimSpace(core.Str(m["ffprobe_path"])),
		LedgerBatch:     int(core.NumOr(m["ledger_batch"], 0)),
		ReuseAlbumDir:   configBoolOr(m["reuse_album_dir"], DefaultReuseAlbumDir),
		Categories:      parseOrganizeCategories(m["categories"]),
		Regions:         parseRegionConfig(m["regions"]),
	}
	if out.Template == "" {
		out.Template = DefaultOrganizeTemplate
	}
	if out.Overwrite == "" {
		out.Overwrite = DefaultOrganizeOverwrite
	}
	return out
}

// parseOrganizeCategories 按 organize.ParseCategoryRules 的口径裁剪分类规则，
// 避免快照里保留未清洗的 dir/keywords/script 供领域层再次处理。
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
		dir := strings.TrimSpace(core.Str(m["dir"]))
		if dir == "" {
			continue
		}
		var kws []string
		if k, ok := m["keywords"].([]interface{}); ok {
			for _, s := range k {
				if v := strings.TrimSpace(core.Str(s)); v != "" {
					kws = append(kws, v)
				}
			}
		}
		cjk, _ := m["cjk"].(bool)
		script := strings.ToLower(strings.TrimSpace(core.Str(m["script"])))
		switch script {
		case "han", "kana", "hangul", "latin":
		default:
			script = ""
		}
		out = append(out, OrganizeCategory{Dir: dir, Keywords: kws, CJK: cjk, Script: script})
	}
	return out
}

func parseRegionConfig(v interface{}) RegionConfig {
	m, _ := v.(map[string]any)
	out := RegionConfig{
		Enabled: configBoolOr(m["enabled"], true),
		Map:     parseConfigStringMap(m["map"]),
		Dirs:    parseConfigStringMap(m["dirs"]),
		Manual:  parseConfigStringMap(m["manual"]),
		Default: core.Str(m["default"]),
		Split:   parseRegionSplitConfig(m["split"]),
	}
	if m != nil {
		list := core.ParseStringList(m["skip"])
		out.Skip = make([]string, 0, len(list))
		for _, item := range list {
			if item = strings.TrimSpace(item); item != "" {
				out.Skip = append(out.Skip, item)
			}
		}
	}
	return out
}

func parseRegionSplitConfig(v interface{}) RegionSplitConfig {
	split, _ := v.(map[string]any)
	mode := DefaultRegionSplitMode
	if rawMode, ok := split["mode"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(rawMode)) {
		case "on":
			mode = "on"
		case "off":
			mode = "off"
		}
	} else if enabled, ok := split["enabled"].(bool); ok {
		if !enabled {
			mode = "off"
		} else if _, explicit := split["male"]; explicit {
			mode = "on"
		}
	}
	name := func(key, def string) string {
		if value := strings.TrimSpace(core.Str(split[key])); value != "" {
			return value
		}
		return def
	}
	return RegionSplitConfig{
		Mode:   mode,
		Male:   name("male", DefaultRegionSplitMale),
		Female: name("female", DefaultRegionSplitFemale),
		Group:  name("group", DefaultRegionSplitGroup),
	}
}

func parseNotifyConfig(v interface{}) NotifyConfig {
	m, _ := v.(map[string]any)
	return NotifyConfig{
		EmailEnabled: core.Truthy(m["email_enabled"]),
		EmailHost:    core.Str(m["email_host"]),
		EmailPort:    parseNotifyPort(m["email_port"]),
		EmailTLS:     configBoolOr(m["email_tls"], DefaultEmailTLS),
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
		Present:      m != nil,
	}
}

// parseNotifyPort 与 notify.portOr 保持同一口径：接受数字或数字字符串，
// 非法值回退 465，供 notify.ConfigFromSnapshot 直接使用。
func parseNotifyPort(v interface{}) int {
	const defaultPort = DefaultEmailPort
	if s := strings.TrimSpace(core.Str(v)); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			n := int(f)
			if core.ValidPort(n) {
				return n
			}
			return defaultPort
		}
	}
	n := int(core.NumOr(v, float64(defaultPort)))
	if !core.ValidPort(n) {
		return defaultPort
	}
	return n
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

// RawView 返回配置顶层的浅拷贝视图（包含未建模的未知键），嵌套值与快照共享。
// 仅用于 /api/config 的完整配置响应投影：调用方只能读嵌套值，修改任何嵌套段前
// 必须先复制成自有对象（httpapi 的脱敏函数已按此约定逐段复制）。
//
// typed-boundary: /api/config 完整配置响应的序列化边界
func (c *Config) RawView() Obj {
	if c == nil {
		return nil
	}
	out := make(Obj, len(c.raw))
	for k, v := range c.raw {
		out[k] = v
	}
	return out
}

// WithOrganizeOverride 返回应用了整理段请求级覆盖的副本。
// typed-boundary: 请求级整理表单 JSON 覆盖与类型化配置段的合并边界
func (c *Config) WithOrganizeOverride(patch map[string]any) *Config {
	return c.cloneWithSectionOverride("organize", patch, func(out *Config, merged map[string]any) {
		out.Organize = parseOrganizeConfig(merged)
	})
}

// WithNotifyOverride 返回应用了通知段请求级覆盖的副本。
// typed-boundary: 请求级通知表单 JSON 覆盖与类型化配置段的合并边界
func (c *Config) WithNotifyOverride(patch map[string]any) *Config {
	return c.cloneWithSectionOverride("notify", patch, func(out *Config, merged map[string]any) {
		out.Notify = parseNotifyConfig(merged)
	})
}

// cloneWithSectionOverride 只复制并合并目标配置子树，不深拷贝整份配置
// （providers/cookies/曲库目录等保持不变）；覆盖结果仍走同一份 schema 解析。
func (c *Config) cloneWithSectionOverride(section string, patch map[string]any, apply func(*Config, map[string]any)) *Config {
	if len(patch) == 0 {
		if c == nil {
			return ConfigFromObj(nil)
		}
		return c
	}
	if c == nil {
		c = ConfigFromObj(nil)
	}
	out := *c
	rawSection, _ := c.raw[section].(map[string]any)
	base := Obj{}
	if rawSection != nil {
		base = core.CloneObj(rawSection)
	}
	merged := MergeObj(base, patch)
	apply(&out, merged)
	raw := make(Obj, len(c.raw)+1)
	for k, v := range c.raw {
		raw[k] = v
	}
	raw[section] = merged
	out.raw = raw
	return &out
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
