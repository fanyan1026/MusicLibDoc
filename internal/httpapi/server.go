package httpapi

// HTTP 服务：静态页面 + JSON API。与前端（web/native 原生 ES module）的接口契约保持一致。

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const VERSION = core.Version

// albumDirInside 判断曲目专辑目录 ad 是否落在选中目录 dir 内（含自身与子目录）。
// 用路径分隔符边界比较，避免 /music/a 把 /music/ab 也算进去。
func albumDirInside(ad, dir string) bool {
	if ad == dir {
		return true
	}
	return strings.HasPrefix(ad, dir+string(filepath.Separator))
}

// selectTagEditTargets 从曲库全集中挑出本次要写标签的曲目：
// 若 idSet 非空，只保留 id 命中的曲目（右侧勾选集合）；无论是否指定 id，
// 每首仍必须落在 dir（含子目录）内，防止伪造/残留 id 越过目录边界写别的文件夹。
// tagEditCoverIntent 判断这次批量改标签是否需要动封面。
// 实写时必须真的有封面字节（cover），绝不凭 has_cover 意图写空封面；
// 预检（dry_run）允许只传 has_cover，省掉 12MB 图的 base64 往返。
func tagEditCoverIntent(body core.Obj, cover []byte, dryRun bool) bool {
	return len(cover) > 0 || (dryRun && core.Truthy(body["has_cover"]))
}

func selectTagEditTargets(all []core.Obj, dirNorm string, idSet map[string]bool) []core.Obj {
	var targets []core.Obj
	for _, t := range all {
		if idSet != nil && !idSet[core.Str(t["id"])] {
			continue
		}
		// 与前端 buildDirTree/tracksInDir 同一套兜底：album_dir 为空的老曲目
		// 用 path 父目录归属目录，否则树里可见、列表和批量写永远选不中。
		ad := core.Str(t["album_dir"])
		if ad == "" {
			if p := core.Str(t["path"]); p != "" {
				ad = filepath.Dir(p)
			}
		}
		if ad == "" {
			continue
		}
		if albumDirInside(filepath.Clean(ad), dirNorm) {
			targets = append(targets, t)
		}
	}
	return targets
}

// albumMetaHasPlatform 判断元数据是否带平台映射。同一 platform id / 封面 /
// manual 状态同时挂到两张卡上会让「版本对比」按旧专辑拉列表、封面错乱，
// 拆分时必须只保留在一边。
func albumMetaHasPlatform(meta core.Obj) bool {
	return core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "" || core.Str(meta["cover"]) != ""
}

// albumMetaWithoutPlatform 只保留卡片展示与用户标签锁字段，去掉平台映射，
// 让拆出去的组走自动匹配（暂时没有封面，匹配成功后恢复）。
func albumMetaWithoutPlatform(meta core.Obj) core.Obj {
	out := core.Obj{}
	for _, k := range []string{"name", "artist", "tag_locked"} {
		if v, ok := meta[k]; ok {
			out[k] = v
		}
	}
	return out
}

// migrateAlbumMetaAfterReid 在标签编辑重算 album_id 后，把匹配元数据迁到新 id。
// reid 是 旧 album_id → 裂出的新 album_id 集合（同一旧组可能裂成多个新组）。
// 迁移策略：
//   - 平台映射只留在一张卡上：旧 id 已无曲目时整体迁到新 id；否则按曲目数
//     决定归属——多数派保留完整元数据，拆出去的少数派只带 name/artist 走
//     自动匹配。同一 platform id / 封面 / manual 挂两张卡会让版本对比按
//     旧专辑拉列表，也让拆分卡显示原专辑封面；
//   - artistChanged 为真表示本次确实改了专辑艺人，此时把每个新组的 meta.artist
//     同步为重算后的组艺人——卡片文字优先取 meta.artist，不同步会出现「卡挂在
//     新歌手节点下、卡上却写旧歌手名」。只在真改时覆盖，避免把已匹配平台的
//     官方艺人名冲掉；
//   - 少数派不写 manual/state，自动匹配不会被永久跳过；
//   - 旧 id 已无曲目归属时删除其元数据，避免幽灵卡。
//
// 注意：旧元数据为空（这张专辑还没匹配过）时绝不凭空写 manual=true——
// 用户改个正确名字往往正是为了让它能匹配上，标了 manual 反而永远跳过。
// 失败只记日志不阻断响应——标签已写进文件，元数据可由用户重新确认。
func migrateAlbumMetaAfterReid(reid map[string]map[string]bool, albumName string, artistChanged bool, recs []core.Obj) {
	if len(reid) == 0 {
		return
	}
	metas := albummeta.LoadAlbumMeta()
	remaining := map[string]int{}
	for _, t := range jobs.TrackList() {
		remaining[core.Str(t["album_id"])]++
	}
	display, displayArtist := map[string]string{}, map[string]string{}
	for _, rec := range recs {
		if v := core.Str(rec["album_name"]); v != "" {
			display[core.Str(rec["album_id"])] = v
		}
		if v := core.Str(rec["album_artist"]); v != "" {
			displayArtist[core.Str(rec["album_id"])] = v
		}
	}
	for oldID, newIDs := range reid {
		oldMeta := core.Obj{}
		if m, ok := metas[oldID].(core.Obj); ok && m != nil {
			oldMeta = core.CopyObj(m)
		}
		oldN := remaining[oldID]
		mainNewID, mainN := "", -1
		for nid := range newIDs {
			if remaining[nid] > mainN || (remaining[nid] == mainN && nid < mainNewID) {
				mainNewID, mainN = nid, remaining[nid]
			}
		}
		// 旧 id 仍有曲目 → 这是一次拆分而非整体改名。平台映射只能留一边：
		// 新组曲目更多时迁到新组并清掉旧卡的平台字段；否则留在旧卡，新组
		// 只带 name/artist。拆分卡暂时没封面，自动匹配成功后恢复。
		// 曲目数相等时归新卡：用户改名的那张卡才该带封面/平台映射，
		// 否则 10 首拆成 5/5 会出现「新名卡没封面、旧名卡有封面」。
		// 改回原名时 new 组清零（oldN==0），映射会整份搬回去，不会来回搬。
		mappingOnNew := oldN == 0 || mainN >= oldN
		if mappingOnNew && oldN > 0 && albumMetaHasPlatform(oldMeta) {
			stripped := albumMetaWithoutPlatform(oldMeta)
			if len(stripped) > 0 {
				if err := albummeta.SaveAlbumMeta(oldID, stripped); err != nil {
					Logf("warn", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
				}
			}
		}
		for nid := range newIDs {
			var meta core.Obj
			if nid == mainNewID && mappingOnNew {
				meta = core.CopyObj(oldMeta)
			} else {
				meta = core.Obj{}
			}
			name := albumName
			if name == "" {
				name = display[nid]
			}
			if name != "" {
				meta["name"] = name
			}
			if artistChanged {
				if a := displayArtist[nid]; a != "" {
					meta["artist"] = a
				}
			}
			// 只改专辑艺人（name 为空）且非主目标时 meta 会是空对象，落盘
			// 只会留下一条无意义的空元数据。
			if len(meta) == 0 {
				continue
			}
			if err := albummeta.SaveAlbumMeta(nid, meta); err != nil {
				Logf("warn", "Failed to migrate album metadata to the new album_id "+nid+"："+err.Error())
				continue
			}
		}
		if oldID != mainNewID && remaining[oldID] == 0 {
			_ = albummeta.DeleteAlbumMeta(oldID)
		}
	}
}

// Logf 由 bootstrap 注入，httpapi 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// applyTrackArtistFields 把曲目演唱者写进索引记录，并同步由它派生的
// artist_main / artist_feat。专辑分组键是 album_artist，不是曲目演唱者，
// 因此这里刻意不动 album_id / artist_id：只写勾选曲目时重算整组会把同组
// 其余曲目留在旧 id 而当场裂卡（与专辑页编辑 artist 的处理一致）。
func applyTrackArtistFields(rec core.Obj, artist string) {
	rec["artist"] = artist
	rec["artist_main"] = scan.ArtistMainOf(artist)
	rec["artist_feat"] = core.ToAnySlice(scan.ArtistFeatOf(artist))
}

// recomputeAlbumIDsForRecs 在标签编辑写入后，按扫描口径整组重算 recs 的
// album_id / artist_id / 专辑艺人字段。
// 扫描流程：先做「未分类专辑」兜底名归并，再按 {album_dir, album_name} 分组、
// 组内 AlbumArtistOf 投票出专辑艺人，整组共享一个 album_id（及其同源的
// artist_id）。这里重建同样的过程——all 是曲库全量曲目，被编辑曲目用本次
// 写入后的 rec 覆盖——逐组投票算新值。必须整组算：逐首拿 artist_main 会让
// 合辑 / feat 专辑按演唱者当场裂成 N 张单曲卡。
// 专辑名或专辑艺人任一变化都要重算（专辑艺人变了组内投票结果就变了）。
// 返回 旧 album_id → 该旧组裂出的新 album_id 集合；新 id 与旧 id 相同时不记录。
func recomputeAlbumIDsForRecs(all, recs []core.Obj) map[string]map[string]bool {
	if len(recs) == 0 {
		return nil
	}
	// 本次涉及的目录；投票组成员取目录内全部曲目（含未被编辑的同名曲目）。
	dirs := map[string]bool{}
	for _, rec := range recs {
		if ad := scan.AlbumDirOf(rec); ad != "" {
			dirs[ad] = true
		}
	}
	// 视图必须是副本：兜底名归并会就地改 album_name / album_display，直接改
	// 曲库内存对象会让前端立刻显示错名。
	view := map[string]core.Obj{}
	for _, t := range all {
		if dirs[scan.AlbumDirOf(t)] {
			view[core.Str(t["id"])] = core.CopyObj(t)
		}
	}
	for _, rec := range recs {
		if id := core.Str(rec["id"]); id != "" {
			view[id] = core.CopyObj(rec)
		}
	}
	flat := make([]core.Obj, 0, len(view))
	for _, t := range view {
		flat = append(flat, t)
	}
	// 与扫描一致：分组前先把「未分类专辑（目录名）」归并到目录真实专辑名，
	// 否则兜底名曲目会单独成组，投票成员比扫描少，算出的 id 与下次扫描不同。
	scan.NormalizeFallbackAlbumNames(flat)
	type groupKey struct{ dir, name string }
	groups := map[groupKey][]core.Obj{}
	for _, t := range flat {
		k := groupKey{scan.AlbumDirOf(t), core.Str(t["album_name"])}
		groups[k] = append(groups[k], t)
	}
	// 同一组的投票结果只算一次（整组 50 首就投票 50 次纯属浪费）。
	infos := map[groupKey]scan.AlbumGroupInfo{}
	reid := map[string]map[string]bool{}
	for _, rec := range recs {
		vt := view[core.Str(rec["id"])]
		if vt == nil {
			continue
		}
		k := groupKey{scan.AlbumDirOf(vt), core.Str(vt["album_name"])}
		g := groups[k]
		if len(g) == 0 {
			continue
		}
		info, ok := infos[k]
		if !ok {
			info = scan.AlbumGroupInfoOf(g)
			infos[k] = info
		}
		if info.AlbumID == "" {
			continue
		}
		old := core.Str(rec["album_id"])
		rec["album_id"] = info.AlbumID
		// artist_id 与 album_id 同源：按歌手范围批量下载 / 修复 / 重试读的是
		// 曲目 artist_id，只改 album_id 会让这些歌当场漏掉，等下次扫描才自愈。
		rec["artist_id"] = info.ArtistID
		rec["album_artist"] = info.AlbumArtist
		rec["album_artist_kind"] = info.Kind
		rec["album_artist_share"] = info.Share
		rec["is_single"] = info.Single
		if old != info.AlbumID {
			if reid[old] == nil {
				reid[old] = map[string]bool{}
			}
			reid[old][info.AlbumID] = true
		}
	}
	return reid
}

// diagnoseStatFailure 在 os.Stat(文件) 失败时区分两种原因：
//   - 文件真的不在（父目录可列、但无此文件）
//   - 应用账号对路径上某层目录无权限（Unix 下父目录无 x 权限时，stat 子进程
//     会返回 ENOENT 伪装成"不存在"，os.IsPermission 为 false，容易被误判为 404）
//
// 做法：从父目录向上找第一个 stat 成功的目录，尝试 os.Open + Readdirnames(1)。
// 列得出 → 目录可读，文件确实不存在；列不出（EACCES）→ 权限问题。
func diagnoseStatFailure(path string) string {
	dir := filepath.Dir(path)
	for i := 0; i < 32; i++ {
		st, err := os.Stat(dir) // #nosec G703 -- dir 来自曲库索引记录的父目录，非请求可控
		if err == nil && st.IsDir() {
			f, err := os.Open(dir) // #nosec G304 G703 -- 只读探测库内路径的父目录权限，非请求可控
			if err != nil {
				return "应用账号对该目录无读取权限：" + dir
			}
			_, err = f.Readdirnames(1)
			_ = f.Close()
			if err != nil && err != io.EOF {
				return "应用账号对该目录无读取权限：" + dir
			}
			// 父目录可读但仍 stat 不到目标文件 → 文件确实不存在
			return "文件在磁盘上不存在：" + filepath.Base(path) + "（所在目录可正常读取）"
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "路径的上级目录都无法访问，极可能是权限问题：" + path
}

// pickRelocated 从多份同名音频候选中，用库里的 album_dir 选出最可能是原曲的那份：
// 先按父目录 basename 精确匹配，再按父目录路径包含 album_dir 匹配；都不匹配
// 返回空（宁可播不了也不播错歌）。繁简统一走 core.ToSimplified。
func pickRelocated(hits []string, albumDir string) string {
	want := strings.ToLower(core.ToSimplified(strings.TrimSpace(filepath.Base(albumDir))))
	if want == "" {
		return ""
	}
	for _, p := range hits {
		if strings.ToLower(core.ToSimplified(filepath.Base(filepath.Dir(p)))) == want {
			return p
		}
	}
	for _, p := range hits {
		if strings.Contains(strings.ToLower(core.ToSimplified(filepath.Dir(p))), want) {
			return p
		}
	}
	return ""
}

// firstSetupMu 保护首次设置的原子性（无密码时接受第一个请求，后续请求拒绝）。
var firstSetupMu sync.Mutex

// errFirstSetupDone 用于在 UpdateConfig 的 mutate 里中止保存（已经设过密码）。
var errFirstSetupDone = errors.New("first setup already done")

// DefaultListenPort 是 fnOS 部署层未写 port 文件时的默认监听端口，
// 与 fpk 启动脚本和安装向导保持一致。
const DefaultListenPort = 8899

// currentListenPort 从 DataDir()/port 文件读当前监听端口（fnOS 部署层配置）。
// 文件不存在或内容非法时返回 DefaultListenPort。
func currentListenPort() int {
	b, err := os.ReadFile(filepath.Join(store.DataDir(), "port"))
	if err != nil {
		return DefaultListenPort
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || p < 1 || p > 65535 {
		return DefaultListenPort
	}
	return p
}

// GatewayPrefix 按飞牛规则由 appName 生成；appName 已统一为 MusicLibDoc。
const GatewayPrefix = "/app/MusicLibDoc"

// dirProbeFailedJSONCap 是 /api/dirprobe 每个音乐根回传的失败目录上限。
// 整库只读时子目录可能上千，全量 JSON 会让设置页首屏明显变慢；
// 完整清单由 /api/dirprobe/failed 以纯文本提供。
const dirProbeFailedJSONCap = 200

type session struct {
	User     string
	Expire   time.Time
	LastSeen time.Time
}

var (
	sessMu   sync.Mutex
	sessions = map[string]session{}
)

const maxSessions = 512

func pruneSessionsLocked(now time.Time) {
	for token, sess := range sessions {
		if !now.Before(sess.Expire) || (!sess.LastSeen.IsZero() && now.Sub(sess.LastSeen) > SessionIdleTimeout) {
			delete(sessions, token)
		}
	}
}

// trimSessionsLocked 在签发新会话前淘汰最旧的一条，防止长期运行后会话表无限增长。
func trimSessionsLocked() {
	if len(sessions) < maxSessions {
		return
	}
	oldestToken := ""
	var oldest time.Time
	for token, sess := range sessions {
		seen := sess.LastSeen
		if seen.IsZero() {
			seen = sess.Expire
		}
		if oldestToken == "" || seen.Before(oldest) {
			oldestToken, oldest = token, seen
		}
	}
	if oldestToken != "" {
		delete(sessions, oldestToken)
	}
}

// --- 版本更新检查（后台缓存 1 小时；失败则静默降级，不影响启动） ---
type UpdateInfo struct {
	Latest    string `json:"latest"`
	Current   string `json:"current"`
	HasUpdate bool   `json:"has_update"`
	URL       string `json:"url"`
	Note      string `json:"note,omitempty"`
}

var (
	updateMu        sync.Mutex
	updateCached    UpdateInfo
	updateExpire    time.Time
	updateLastForce time.Time
)

const updateRepo = provider.GitHubReleaseLatestURL

// 设置页「网络连通性」检测的三个固定目标。
const (
	netProbeLRCLIB  = "lrclib.net:443"
	netProbeNetease = "music.163.com:443"
	netProbeQQ      = "u.y.qq.com:443"
)

var netProbeHosts = []string{netProbeLRCLIB, netProbeNetease, netProbeQQ}

// 更新检查的缓存与网络等待：成功结果缓存 1 小时，失败/异常缓存 15 分钟，
// 强制刷新 60 秒内只真正出网一次。
const (
	updateHTTPTimeout      = 8 * time.Second
	updateFailTTL          = 15 * time.Minute
	updateSuccessTTL       = time.Hour
	updateForceMinInterval = time.Minute
)

// HTTP 层里的等待窗口：缓存维护长轮询、平台连通性探测、网络探测拨号，
// 以及按文件名兜底找路径的索引缓存。
const (
	coverGCStatusWait     = 20 * time.Second
	coverGCStatusPoll     = 200 * time.Millisecond
	providerProbeTimeout  = 45 * time.Second
	netProbeDialTimeout   = 4 * time.Second
	audioRelocateIndexTTL = 5 * time.Minute
)

func CheckUpdate(force bool) UpdateInfo {
	// 强制刷新也必须在同一把锁内完成网络请求，避免并发 force=1 穿透缓存，
	// 同时向 GitHub 发出多份请求并互相覆盖结果。
	updateMu.Lock()
	defer updateMu.Unlock()
	if !force && !updateExpire.IsZero() && time.Now().Before(updateExpire) {
		return updateCached
	}
	// force=1 是外部请求放大器：同一进程 60 秒内只允许真正出网一次。
	if force && !updateLastForce.IsZero() && time.Since(updateLastForce) < updateForceMinInterval {
		if updateCached.Current != "" {
			return updateCached
		}
		return UpdateInfo{Current: VERSION}
	}
	if force {
		updateLastForce = time.Now()
	}
	info := UpdateInfo{Current: VERSION}
	client := &http.Client{Timeout: updateHTTPTimeout}
	req, err := http.NewRequest("GET", updateRepo, nil)
	if err != nil {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	req.Header.Set("User-Agent", "MusicLibDoc/"+VERSION)
	resp, err := client.Do(req)
	if err != nil {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	var body struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	decodeErr := json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close() // #nosec G104 -- 响应体已交给 Decoder 读尽，Close 错误不改变更新检查结果
	if resp.StatusCode >= 400 || decodeErr != nil || body.TagName == "" {
		updateCached = info
		updateExpire = time.Now().Add(updateFailTTL)
		return info
	}
	latest := strings.TrimPrefix(body.TagName, "v")
	info.Latest = latest
	info.URL = body.HTMLURL
	info.HasUpdate = compareSemver(latest, VERSION) > 0
	info.Note = FirstParagraph(body.Body)

	updateCached = info
	updateExpire = time.Now().Add(updateSuccessTTL)
	return info
}

func compareSemver(a, b string) int {
	ap := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' })
	bp := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < len(ap) || i < len(bp); i++ {
		var an, bn int
		if i < len(ap) {
			n, _ := strconv.Atoi(ap[i])
			an = n
		}
		if i < len(bp) {
			n, _ := strconv.Atoi(bp[i])
			bn = n
		}
		if an != bn {
			if an > bn {
				return 1
			}
			return -1
		}
	}
	return 0
}

func FirstParagraph(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	idx := strings.IndexAny(s, "\n#")
	if idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	// 按 rune 截断：Release Note 首段常含中文，按字节切会把多字节字符劈成
	// 半个 UTF-8 序列，JSON 里变成 replacement char（更新提示乱码）。
	// 保留 200 个 rune 的预算，语义与原 200 字节接近但不会切坏字符。
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}

// trackForViewer 去掉普通飞牛访客不应看到的绝对路径。
// 曲库字段是内部记录，viewer 只需要展示标题/歌手/专辑/状态，不需要部署目录结构。
func trackForViewer(t core.Obj) core.Obj {
	cp := core.CopyObj(t)
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		delete(cp, k)
	}
	return cp
}

// viewerAlbum 复制专辑视图并去掉部署目录。只复制单层字段，不能直接改缓存对象。
func viewerAlbum(a core.Obj) core.Obj {
	cp := core.CopyObj(a)
	delete(cp, "dir")
	delete(cp, "path")
	return cp
}

func viewerAlbums(v interface{}) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, a := range list {
			out = append(out, viewerAlbum(a))
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
				out = append(out, viewerAlbum(a))
			} else {
				out = append(out, it)
			}
		}
		return out
	}
	return v
}

func viewerOrphans(v interface{}) interface{} {
	switch list := v.(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(list))
		for _, o := range list {
			cp := core.CopyObj(o)
			delete(cp, "path")
			out = append(out, cp)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(list))
		for _, it := range list {
			if o, ok := it.(core.Obj); ok {
				cp := core.CopyObj(o)
				delete(cp, "path")
				out = append(out, cp)
			} else {
				out = append(out, it)
			}
		}
		return out
	}
	return v
}

// libraryForViewer 去掉只读访客不应看到的绝对路径。专辑在 /api/library
// 的 albums 和 artists[].albums 各有一份，两处都要脱敏，否则换条路径就能拿到目录。
func libraryForViewer(lib core.Obj) core.Obj {
	cp := core.CopyObj(lib)
	cp["albums"] = viewerAlbums(cp["albums"])
	cp["orphans"] = viewerOrphans(cp["orphans"])
	switch artists := cp["artists"].(type) {
	case []core.Obj:
		out := make([]core.Obj, 0, len(artists))
		for _, a := range artists {
			ac := core.CopyObj(a)
			ac["albums"] = viewerAlbums(ac["albums"])
			out = append(out, ac)
		}
		cp["artists"] = out
	case []interface{}:
		out := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if a, ok := it.(core.Obj); ok {
				ac := core.CopyObj(a)
				ac["albums"] = viewerAlbums(ac["albums"])
				out = append(out, ac)
			} else {
				out = append(out, it)
			}
		}
		cp["artists"] = out
	}
	return cp
}

// viewerSkeleton 同时做「只读访客脱敏」和「骨架剥离曲目」，一次复制完成。
// 以前先 libraryForViewer 复制整份曲库（每张专辑都复制一遍），再 Skeleton
// 又逐张专辑复制一遍，大库首屏要多付一整轮对象分配。
func viewerSkeleton(lib core.Obj) core.Obj {
	if lib == nil {
		return nil
	}
	out := core.CopyObj(lib)
	skel := func(a core.Obj) core.Obj {
		c := core.CopyObj(a)
		delete(c, "dir")
		delete(c, "path")
		delete(c, "tracks")
		return c
	}
	byID := map[string]core.Obj{}
	switch list := lib["albums"].(type) {
	case []core.Obj:
		sk := make([]core.Obj, 0, len(list))
		for _, a := range list {
			c := skel(a)
			sk = append(sk, c)
			byID[core.Str(a["id"])] = c
		}
		out["albums"] = sk
	case []interface{}:
		sk := make([]interface{}, 0, len(list))
		for _, it := range list {
			if a, ok := it.(core.Obj); ok {
				c := skel(a)
				sk = append(sk, c)
				byID[core.Str(a["id"])] = c
				continue
			}
			sk = append(sk, it)
		}
		out["albums"] = sk
	}
	subAlbums := func(v interface{}) interface{} {
		switch list := v.(type) {
		case []core.Obj:
			res := make([]core.Obj, 0, len(list))
			for _, al := range list {
				if c, ok := byID[core.Str(al["id"])]; ok {
					res = append(res, c)
					continue
				}
				res = append(res, skel(al))
			}
			return res
		case []interface{}:
			res := make([]interface{}, 0, len(list))
			for _, it := range list {
				if al, ok := it.(core.Obj); ok {
					if c, hit := byID[core.Str(al["id"])]; hit {
						res = append(res, c)
						continue
					}
					res = append(res, skel(al))
					continue
				}
				res = append(res, it)
			}
			return res
		}
		return v
	}
	switch artists := lib["artists"].(type) {
	case []core.Obj:
		as := make([]core.Obj, 0, len(artists))
		for _, ar := range artists {
			c := core.CopyObj(ar)
			c["albums"] = subAlbums(ar["albums"])
			as = append(as, c)
		}
		out["artists"] = as
	case []interface{}:
		as := make([]interface{}, 0, len(artists))
		for _, it := range artists {
			if ar, ok := it.(core.Obj); ok {
				c := core.CopyObj(ar)
				c["albums"] = subAlbums(ar["albums"])
				as = append(as, c)
				continue
			}
			as = append(as, it)
		}
		out["artists"] = as
	}
	if v, ok := lib["orphans"]; ok {
		out["orphans"] = viewerOrphans(v)
	}
	return out
}

func Handler(assets fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/health", handleHealth)

	// 配置损坏恢复：不要求登录（配置损坏后管理员凭据也随默认配置丢失），
	// 但只允许飞牛网关管理员或本机回环调用，避免局域网任意用户覆盖配置。
	mux.HandleFunc("/api/config/restore-corrupt", handleConfigRestoreCorrupt)

	mux.HandleFunc("/api/update", RequireAuth(handleUpdate))

	mux.HandleFunc("/api/login", handleLogin)

	mux.HandleFunc("/api/logout", handleLogout)

	mux.HandleFunc("/api/password", RequireAuth(handlePassword))

	mux.HandleFunc("/api/config", RequireAuth(handleConfig))

	mux.HandleFunc("/api/artist-aliases/suggest", RequireAuth(handleArtistAliasSuggest))

	mux.HandleFunc("/api/status", RequireAuth(handleStatus))

	mux.HandleFunc("/api/library", RequireAuth(handleLibrary))

	// 单张专辑：骨架版曲库里没有曲目，前端打开专辑时按 id 补这一张。
	// 从完整视图里取，不重算，保证和列表里的统计口径一致。
	mux.HandleFunc("/api/library/album", RequireAuth(handleLibraryAlbum))

	// 自动整理预览：只算路径，不碰文件（P1）。
	// 放在 /api/tracks 之前注册，和曲库读接口归在一起。
	mux.HandleFunc("/api/organize/preview", RequireAuth(handleOrganizePreview))
	// 执行整理与入库账本。执行是任务化的，前端拿 job_id 看进度；
	// 账本只读，撤销是唯一的写操作。
	mux.HandleFunc("/api/organize/run", RequireAuth(handleOrganizeRun))
	mux.HandleFunc("/api/organize/one", RequireAuth(handleOrganizeOne))
	mux.HandleFunc("/api/organize/tags", RequireAuth(handleOrganizeTags))
	mux.HandleFunc("/api/organize/tags/batch", RequireAuth(handleOrganizeTagsBatch))
	mux.HandleFunc("/api/organize/style", RequireAuth(handleOrganizeStyle))
	// CUE 分割：整轨 + .cue → 分轨，落在待整理目录里等入库。
	mux.HandleFunc("/api/cue/list", RequireAuth(handleCueList))
	mux.HandleFunc("/api/cue/split", RequireAuth(handleCueSplit))
	mux.HandleFunc("/api/cue/tag", RequireAuth(handleCueTag))
	mux.HandleFunc("/api/artist-regions", RequireAuth(handleRegions))
	mux.HandleFunc("/api/artist-regions/check", RequireAuth(handleRegionCheck))
	mux.HandleFunc("/api/library/top-dirs", RequireAuth(handleLibraryTopDirs))
	mux.HandleFunc("/api/artist-regions/forget", RequireAuth(handleRegionForget))
	mux.HandleFunc("/api/artist-regions/manual", RequireAuth(handleRegionManual))
	mux.HandleFunc("/api/intake/recent", RequireAuth(handleIntakeRecent))
	mux.HandleFunc("/api/intake/revert", RequireAuth(handleIntakeRevert))
	mux.HandleFunc("/api/intake/forget", RequireAuth(handleIntakeForget))
	mux.HandleFunc("/api/intake/mark", RequireAuth(handleIntakeMark))
	mux.HandleFunc("/api/intake/move", RequireAuth(handleIntakeMove))

	mux.HandleFunc("/api/tracks", RequireAuth(handleTracks))

	mux.HandleFunc("/api/track", RequireAuth(handleTrackOne))

	mux.HandleFunc("/api/job", RequireAuth(handleJobOne))

	mux.HandleFunc("/api/jobs", RequireAuth(handleJobs))

	mux.HandleFunc("/api/job/retry", RequireAuth(handleJobRetry))

	mux.HandleFunc("/api/audit", RequireAuth(handleAudit))

	mux.HandleFunc("/api/job/cancel", RequireAuth(handleJobCancel))

	mux.HandleFunc("/api/scan", RequireAuth(handleScanStart))

	mux.HandleFunc("/api/fix", RequireAuth(handleFix))

	mux.HandleFunc("/api/download", RequireAuth(handleDownload))

	mux.HandleFunc("/api/verify", RequireAuth(handleVerify))

	mux.HandleFunc("/api/fix/quick", RequireAuth(handleFixQuick))

	mux.HandleFunc("/api/auto", RequireAuth(handleAuto))

	mux.HandleFunc("/api/auto-scrape", RequireAuth(handleAutoScrape))

	mux.HandleFunc("/api/notify/test", RequireAuth(handleNotifyTest))

	mux.HandleFunc("/api/candidates", RequireAuth(handleCandidates))

	mux.HandleFunc("/api/candidates/save", RequireAuth(handleCandidatesSave))

	mux.HandleFunc("/api/preview", RequireAuth(handlePreview))

	mux.HandleFunc("/api/lrc/edit", RequireAuth(handleLrcEdit))

	mux.HandleFunc("/api/lrc/save", RequireAuth(handleLrcSave))

	mux.HandleFunc("/api/lrc/offset", RequireAuth(handleLrcOffset))

	mux.HandleFunc("/api/lyrics", RequireAuth(handleLyrics))

	mux.HandleFunc("/api/audio", RequireAuth(handleAudio))

	// 目录访问体检：只返回用户手动触发过的全库体检结果，绝不自动探测。
	// 没体检过时 probed=false，前端显示「未体检」，不默认给全库打绿勾。
	// 只读访客不能看：结果含音乐目录的绝对路径，且排错是管理员职责。
	mux.HandleFunc("/api/dirprobe", RequireAuth(handleDirProbe))

	// 完整失败目录清单（纯文本下载）。体检结果里被截断的部分只能从这里拿到；
	// 内容包含完整文件系统路径，和 /api/dirprobe 一样拒绝只读访客。
	mux.HandleFunc("/api/dirprobe/failed", RequireAuth(handleDirProbeFailed))

	// 最近一次扫描的完整诊断清单（纯文本下载）。任务 summary 里的 skipped_dirs
	// 只保留前 200 条，被截断的跳过目录、可疑空根和不可访问的音乐根只能从这里
	// 拿到。内容包含完整文件系统路径，和目录体检一样拒绝只读访客。
	mux.HandleFunc("/api/scan/skipped", RequireAuth(handleScanSkipped))

	// 手动全库体检：后台遍历所有音乐目录（会唤醒磁盘），不设目录上限。
	// 已有一轮在跑时 TryLock 会被拒绝，返回 already_running，不让用户误以为已触发。
	mux.HandleFunc("/api/dirprobe/refresh", RequireAuth(handleDirProbeRefresh))

	// 取消正在进行的全库体检：保留上一次的完整结果，不写入半份结论。
	mux.HandleFunc("/api/dirprobe/cancel", RequireAuth(handleDirProbeCancel))

	// Diagnostics: 打开 http://NAS:8899/api/diag/audio?track=<id> 看试听管线断在哪一步。
	// 逐段返回：曲目是否存在、库里的 path、stat 结果、是否在音乐目录、ACL、
	// 封面/转码判定与缓存路径、最终能否 os.Open。定位「试听 404」用。
	mux.HandleFunc("/api/diag/audio", RequireAuth(handleDiagAudio))

	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(handleDiagCover))

	mux.HandleFunc("/api/track/cover", RequireAuth(handleTrackCover))

	mux.HandleFunc("/api/cover", RequireAuth(handleCover))

	mux.HandleFunc("/api/report", RequireAuth(handleReport))

	mux.HandleFunc("/api/logs", RequireAuth(handleLogs))

	mux.HandleFunc("/api/cache", RequireAuth(handleCache))

	// 手动清理封面缓存：删曲库无引用的缓存。专辑目录里的 cover.jpg 原图不碰；
	// 根目录 64 位 hex 是专辑封面的派生缩略图，属于可重建缓存，会被清掉。
	// force 也只保留 2 分钟「刚写入」保护，因此必须持有扫描槽位：否则扫描已落盘、
	// 尚未 replace 的新封面会被当成无引用文件删掉，曲库提交后便指向 404。
	mux.HandleFunc("/api/cover/gc", RequireAuth(handleCoverGC))

	// 轻量互斥状态：设置页在「任务进行中」时用它轮询何时恢复清理按钮，
	// 避免每 5 秒重新统计一次封面目录（大库上是实打实的磁盘 IO）。
	// 单独路径而不是复用 /api/cover/gc：后者在 postOnlyAPIs 清单里，只允许 POST。
	mux.HandleFunc("/api/cover/gc/status", RequireAuth(handleCoverGCStatus))

	mux.HandleFunc("/api/cache/clear", RequireAuth(handleCacheClear))

	mux.HandleFunc("/api/sources", RequireAuth(handleSources))

	mux.HandleFunc("/api/cookie/check", RequireAuth(handleCookieCheck))

	mux.HandleFunc("/api/netprobe", RequireAuth(handleNetprobe))

	mux.HandleFunc("/api/track/flag", RequireAuth(handleTrackFlag))

	mux.HandleFunc("/api/track/flag-batch", RequireAuth(handleTrackFlagBatch))

	mux.HandleFunc("/api/album/versions", RequireAuth(handleAlbumVersions))

	mux.HandleFunc("/api/album/download/preview", RequireAuth(handleAlbumDownloadPreview))

	mux.HandleFunc("/api/album/name", RequireAuth(handleAlbumName))

	mux.HandleFunc("/api/album/unmatch", RequireAuth(handleAlbumUnmatch))

	mux.HandleFunc("/api/album/meta/edit", RequireAuth(handleAlbumMetaEdit))

	// 目录视图专属：按勾选曲目批量写 album / album_artist 标签，可选统一替换内嵌封面。
	// 与 album/meta/edit 的区别是按 album_dir 取曲目，不走 album_id 归并，
	// 因此同名多版本/被并到一张卡的专辑也能按各自文件夹分别写。
	// ids 是右侧勾选集合：给了就只写这些曲目，且每首仍必须落在 dir（含子目录）内，
	// 防止伪造 id 越过目录边界写别的文件夹；不给 ids 才兼容旧调用按整目录写。
	// 批量改标签时是否「要动封面」：实写必须拿到真实字节；预检允许只传意图位。
	// 抽成包级函数便于单测（预检传 12MB base64 只为拿回“将会写入”不值当）。
	mux.HandleFunc("/api/tracks/tags/edit", RequireAuth(handleTracksTagsEdit))

	mux.HandleFunc("/api/album/tag/preview", RequireAuth(handleAlbumTagPreview))

	mux.HandleFunc("/api/albums/resolve", RequireAuth(handleAlbumsResolve))

	// 静态资源与首页：具体逻辑在 server_static.go，这里只传依赖。
	sub, _ := fs.Sub(assets, "web")
	mux.HandleFunc("/", newStaticRoot(assets, sub))
	return GuardedHandler(mux)
}

// handleScanSkipped 下载最近一次扫描的完整诊断清单。任务 summary 里的
// skipped_dirs 被截断到 200 条（避免 /api/jobs 轮询 JSON 过大），这里给全量。
// 内容包含完整的文件系统路径，因此和目录体检失败清单一样拒绝只读访客。
func handleScanSkipped(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_scan_diag_denied", "只读访客不能查看扫描诊断清单", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	var b strings.Builder
	jobID := strings.TrimSpace(r.URL.Query().Get("job_id"))
	if jobID == "" {
		WriteErrC(w, 400, "missing_job_id", "缺少 job_id", nil)
		return
	}
	diag := jobs.LastScanDiag(jobID)
	if diag == nil {
		b.WriteString("该任务的扫描诊断清单已过期（只保留最近 30 个任务），请重新扫描后再下载。\n")
	} else if len(diag.Skipped) == 0 && len(diag.EmptyRoots) == 0 && len(diag.BadRoots) == 0 {
		b.WriteString("该任务没有读取失败的目录。\n")
	} else {
		fmt.Fprintf(&b, "扫描任务：%s（%s）\n\n", diag.Title, diag.At.Format("2006-01-02 15:04:05"))
		writeScanDiagSection(&b, "读取失败目录", diag.Skipped)
		writeScanDiagSection(&b, "可疑空根（上次有曲目、本次 0 首，旧记录已保留）", diag.EmptyRoots)
		writeScanDiagSection(&b, "不可访问的音乐根", diag.BadRoots)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="scan-skipped.txt"`)
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
}

// writeScanDiagSection 把一个诊断分组写进纯文本下载内容；空分组直接跳过，
// 避免清单里出现只有标题、下面没有路径的空段。
func writeScanDiagSection(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "== %s（%d 个）==\n", title, len(items))
	for _, p := range items {
		b.WriteString(p)
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

// gatewayLocationWriter 把应用内部产生的绝对跳转（例如 /login.html）
// 补上飞牛网关前缀，避免在 HTTPS 网关页面里跳到 NAS 根目录。
type gatewayLocationWriter struct {
	http.ResponseWriter
	prefix string
}
