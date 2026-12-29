package store

// 类型化只读快照：只读路径不再为单个字段深拷贝整份配置 map。
// 它是配置 schema 的类型化读取视图，不是领域生效配置的唯一实现：
// store 只补齐自身 schema 的标量默认值；organize/notify 等领域的默认值与
// 范围钳制仍由领域 ConfigFrom 负责，调用方不能把这里的原始字段直接当作
// 领域生效值使用。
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

// NetConfig 是网络偏好配置；PreferIPv4Set 保留“显式写 bool”的语义。
type NetConfig struct {
	PreferIPv4    bool
	PreferIPv4Set bool
	Proxy         string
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

// WatchConfig 是目录监听配置。
type WatchConfig struct {
	Enabled            bool
	DebounceSeconds    int
	DebounceSecondsSet bool
}

// OrganizeConfig 是自动整理配置。
type OrganizeConfig struct {
	OrganizeSet        bool
	Inbox              string
	Root               string
	Template           string
	Overwrite          string
	Style              string
	Categories         []OrganizeCategory
	DeleteSource       bool
	AutoIngest         bool
	AutoIngestDelay    int
	AutoIngestDelaySet bool
	VerifyIntegrity    bool
	VerifyIntegritySet bool
	FFmpegPath         string
	FFprobePath        string
	LedgerBatch        int
	ReuseAlbumDir      bool
	ReuseAlbumDirSet   bool
	Regions            RegionConfig
}

// OrganizeCategory 是整理分类规则（已按领域解析口径裁剪）。
type OrganizeCategory struct {
	Dir      string
	Keywords []string
	CJK      bool
	Script   string
}

// RegionConfig 是歌手地区归类配置；EnabledSet 保留“是否显式写 bool”的语义。
type RegionConfig struct {
	RegionsSet  bool
	Enabled     bool
	EnabledSet  bool
	Map         map[string]string
	MapExplicit bool
	Dirs        map[string]string
	Manual      map[string]string
	Default     string
	Skip        []string
	Split       RegionSplitConfig
}

// RegionSplitConfig 是地区细分层配置；ModeSet/EnabledSet 保留旧配置的
// mode 优先、enabled 兼容语义。
type RegionSplitConfig struct {
	Mode       string
	ModeSet    bool
	Enabled    bool
	EnabledSet bool
	Male       string
	MaleSet    bool
	Female     string
	Group      string
}

// NotifyConfig 是通知通道配置；EmailPort 按通知域规则解析（默认 465），
// EmailTLS/NotifySet 保留“是否显式配置”的语义供领域层补默认值。
type NotifyConfig struct {
	EmailEnabled bool
	EmailHost    string
	EmailPort    int
	EmailTLS     bool
	EmailTLSSet  bool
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
	NotifySet    bool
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
		raw:                    cfg,
	}
	return c
}

func parseNetConfig(v interface{}) NetConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return NetConfig{}
	}
	prefer, preferSet := m["prefer_ipv4"].(bool)
	return NetConfig{
		PreferIPv4:    prefer,
		PreferIPv4Set: preferSet,
		Proxy:         core.Str(m["proxy"]),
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
	return WatchConfig{
		Enabled:            core.Truthy(m["enabled"]),
		DebounceSeconds:    int(core.NumOr(m["debounce_seconds"], 0)),
		DebounceSecondsSet: configNumSet(m["debounce_seconds"]),
	}
}

func parseOrganizeConfig(v interface{}) OrganizeConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return OrganizeConfig{}
	}
	verify, verifySet := m["verify_integrity"].(bool)
	out := OrganizeConfig{
		OrganizeSet:        len(m) > 0,
		Inbox:              core.Str(m["inbox"]),
		Root:               core.Str(m["root"]),
		Template:           core.Str(m["template"]),
		Overwrite:          core.Str(m["overwrite"]),
		Style:              core.Str(m["style"]),
		DeleteSource:       core.Truthy(m["delete_source"]),
		AutoIngest:         core.Truthy(m["auto_ingest"]),
		AutoIngestDelay:    int(core.NumOr(m["auto_ingest_delay"], 0)),
		AutoIngestDelaySet: configNumSet(m["auto_ingest_delay"]),
		VerifyIntegrity:    verify,
		VerifyIntegritySet: verifySet,
		FFmpegPath:         core.Str(m["ffmpeg_path"]),
		FFprobePath:        core.Str(m["ffprobe_path"]),
		LedgerBatch:        int(core.NumOr(m["ledger_batch"], 0)),
		ReuseAlbumDir:      configBoolOr(m["reuse_album_dir"], false),
		Categories:         parseOrganizeCategories(m["categories"]),
		Regions:            parseRegionConfig(m["regions"]),
	}
	if b, ok := m["reuse_album_dir"].(bool); ok {
		out.ReuseAlbumDirSet = true
		out.ReuseAlbumDir = b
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
	if m == nil {
		return RegionConfig{}
	}
	enabled, enabledSet := m["enabled"].(bool)
	out := RegionConfig{
		RegionsSet:  true,
		Enabled:     enabled,
		EnabledSet:  enabledSet,
		Map:         parseConfigStringMap(m["map"]),
		MapExplicit: core.Truthy(m["map_explicit"]),
		Dirs:        parseConfigStringMap(m["dirs"]),
		Manual:      parseConfigStringMap(m["manual"]),
		Default:     core.Str(m["default"]),
		Skip:        core.ParseStringList(m["skip"]),
	}
	if split, _ := m["split"].(map[string]any); split != nil {
		mode, modeSet := split["mode"].(string)
		en, enSet := split["enabled"].(bool)
		_, maleSet := split["male"]
		out.Split = RegionSplitConfig{
			Mode:       mode,
			ModeSet:    modeSet,
			Enabled:    en,
			EnabledSet: enSet,
			Male:       core.Str(split["male"]),
			MaleSet:    maleSet,
			Female:     core.Str(split["female"]),
			Group:      core.Str(split["group"]),
		}
	}
	return out
}

func configNumSet(v interface{}) bool {
	switch v.(type) {
	case float64, float32, int, int32, int64, uint64:
		return true
	}
	return false
}

func parseNotifyConfig(v interface{}) NotifyConfig {
	m, _ := v.(map[string]any)
	if m == nil {
		return NotifyConfig{EmailPort: 465}
	}
	tls, tlsSet := m["email_tls"].(bool)
	return NotifyConfig{
		EmailEnabled: core.Truthy(m["email_enabled"]),
		EmailHost:    core.Str(m["email_host"]),
		EmailPort:    parseNotifyPort(m["email_port"]),
		EmailTLS:     tls,
		EmailTLSSet:  tlsSet,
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
		NotifySet:    true,
	}
}

// parseNotifyPort 与 notify.portOr 保持同一口径：接受数字或数字字符串，
// 非法值回退 465，供 notify.ConfigFromSnapshot 直接使用。
func parseNotifyPort(v interface{}) int {
	const defaultPort = 465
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
