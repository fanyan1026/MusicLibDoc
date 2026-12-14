package httpapi

// HTTP 服务：静态页面 + JSON API。与前端（web/native 原生 ES module）的接口契约保持一致。

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
	"io"
	"io/fs"
	"net"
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

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		// first_setup 只表示「还没有管理员凭据」，绝不返回设置码本身。
		cfg := store.LoadConfig()
		_, hasAuth := store.AuthOf(cfg)
		firstSetup := !hasAuth
		mustChange := store.MustChangePassword(cfg)
		setupCodeRequired := firstSetup && !GatewayAdmin(r) && !LoopbackClient(r)

		initialPassword := ""
		initialPasswordFile := ""
		if mustChange {
			// 初始密码文件路径也只给网关管理员/本机回环；匿名调用方只需知道
			// “是否需要改密”，不能拿到部署数据目录的绝对路径。
			if GatewayAdmin(r) || LoopbackClient(r) {
				initialPasswordFile = store.InitialPasswordPath()
			}
			// 初始密码明文仍只返回给飞牛网关管理员；本机回环 TCP 不再返回明文，
			// 避免同机非 root 进程在首次改密前直接读到管理员密码。
			if GatewayAdmin(r) {
				initialPassword = store.InitialPassword()
			}
		}
		configCorrupt := store.ConfigCorrupt()
		restoreAllowed := GatewayAdmin(r) || LoopbackClient(r)
		configBackup := ""
		if configCorrupt && restoreAllowed {
			configBackup = store.ConfigRestoreCandidate()
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "version": VERSION,
			"token_enabled": hasAuth, "setup_required": firstSetup, "first_setup": firstSetup,
			"must_change_password":   mustChange,
			"initial_password":       initialPassword,
			"initial_password_file":  initialPasswordFile,
			"setup_code_required":    setupCodeRequired,
			"config_corrupt":         configCorrupt,
			"config_backup":          configBackup,
			"config_restore_allowed": restoreAllowed,
			"viewer":                 GatewayViewer(r),
			"gateway_admin":          GatewayAdmin(r),
			"platform":               "go", "uptime": int(time.Since(startedAt).Seconds())})
	})

	// 配置损坏恢复：不要求登录（配置损坏后管理员凭据也随默认配置丢失），
	// 但只允许飞牛网关管理员或本机回环调用，避免局域网任意用户覆盖配置。
	mux.HandleFunc("/api/config/restore-corrupt", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
			return
		}
		if !GatewayAdmin(r) && !LoopbackClient(r) {
			WriteErrC(w, http.StatusForbidden, "config_restore_admin_only", "只允许飞牛网关管理员或 NAS 本机恢复配置", nil)
			return
		}
		if !store.ConfigCorrupt() {
			WriteErrC(w, 409, "config_restore_not_corrupt", "配置当前不处于损坏状态，无需恢复", nil)
			return
		}
		source := r.URL.Query().Get("source")
		restored, err := store.RestoreConfigBackup(source)
		if err != nil {
			WriteErrE(w, 400, err, "config_restore_failed")
			return
		}
		// 这条路由绕过 RequireAuth，不经过统一写操作审计中间件；恢复配置属于
		// 敏感操作，成功时必须自己补一条，否则账本里看不到谁在什么时候恢复过。
		if err := store.AppendAudit("恢复损坏配置", "config_restore_corrupt", restored, auditUserName(r), http.StatusOK, "source="+source); err != nil {
			Logf("WARN", "Failed to write the operation audit log: "+err.Error())
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "restored_from": restored})
	})

	mux.HandleFunc("/api/update", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		force := r.URL.Query().Get("force") == "1"
		info := CheckUpdate(force)
		WriteJSON(w, 200, info)
	}))

	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.Redirect(w, r, "/login.html", http.StatusFound)
			return
		}
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		user := strings.TrimSpace(core.Str(body["username"]))
		pass := core.Str(body["password"])
		if e := CredentialLengthErrorC(user, pass); e != nil {
			WriteErrE(w, http.StatusBadRequest, e, "credential_invalid")
			return
		}
		// 账号+IP 与独立来源两层计数：攻击者不断更换账号也不能绕过来源限流。
		// 网关下来源取网关用户 ID，避免全站共用一个桶被一键锁死。
		ip := LoginPeerKey(r)
		key := ip + "|" + strings.ToLower(user)
		if wait, locked := LoginPeerLocked(ip); locked {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			WriteErrC(w, http.StatusTooManyRequests, "login_rate_limited",
				fmt.Sprintf("登录尝试过于频繁，请 %d 秒后再试", int(wait.Seconds())),
				core.Obj{"seconds": int(wait.Seconds())})
			return
		}
		if wait, locked := LoginLocked(key); locked {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			WriteErrC(w, http.StatusTooManyRequests, "login_rate_limited",
				fmt.Sprintf("登录尝试过于频繁，请 %d 秒后再试", int(wait.Seconds())),
				core.Obj{"seconds": int(wait.Seconds())})
			return
		}
		cfg := store.LoadConfig()
		curUser, has := store.AuthOf(cfg)
		if !has {
			// 配置损坏时内存里是默认配置，管理员凭据看起来“丢失”。此时如果
			// 继续首设，会把损坏文件的可恢复内容彻底覆盖，必须等显式恢复。
			if store.ConfigCorrupt() {
				WriteErrC(w, 409, "first_setup_config_corrupt", "配置文件损坏，已停止首次设置；请先从 .corrupt 备份或有效快照恢复配置", nil)
				return
			}
			// 首次设置：局域网直连必须带数据目录 setup-code.txt 里的一次性
			// 设置码，否则同网段任何人都能在主人打开页面之前抢注管理员
			// （AUTH-01）。只有飞牛网关管理员和本机回环免码；普通网关用户
			// 即使能打开图标，也不能抢注管理员。
			exempt := GatewayAdmin(r) || LoopbackClient(r)
			if !exempt && !store.SetupCodeOK(core.Str(body["setup_code"])) {
				LoginFail(key)
				LoginPeerFail(ip)
				WriteErrC(w, http.StatusForbidden, "setup_code_invalid", "设置码不正确：请查看应用数据目录下的 setup-code.txt（仅本机可读，设置成功后自动删除）", nil)
				return
			}
			// 接受 username + password + 可选的 music_dirs + listen_port。
			if e := PasswordPolicyErrorC(pass); e != nil {
				WriteErrE(w, 400, e, "password_policy_invalid")
				return
			}
			wantUser := user
			if wantUser == "" {
				wantUser = "admin"
			}
			// 可选：音乐目录（先解析，真正写入放在 cfgMu 锁内）
			var dirs []interface{}
			if v, ok := body["music_dirs"]; ok {
				for _, p := range core.ParseStringList(v) {
					p = strings.TrimSpace(p)
					if p != "" && store.ValidMusicDir(p) {
						dirs = append(dirs, filepath.Clean(p))
					}
				}
			}
			// 原子写入：走 store.UpdateConfig 的 cfgMu，与并发的 /api/config 保存
			// 序列化，避免两边各自读旧快照后互相覆盖。
			firstSetupMu.Lock()
			err := store.UpdateConfig(func(cfg2 core.Obj) error {
				if _, has2 := store.AuthOf(cfg2); has2 {
					return errFirstSetupDone
				}
				cfg2["username"] = wantUser
				cfg2["must_change_password"] = false
				store.SetPassword(cfg2, pass)
				if len(dirs) > 0 {
					cfg2["music_dirs"] = dirs
				}
				return nil
			})
			firstSetupMu.Unlock()
			if errors.Is(err, errFirstSetupDone) {
				WriteErrC(w, 409, "first_setup_done", "已完成首次设置，请直接登录", nil)
				return
			}
			if err != nil {
				WriteErrC(w, 500, "config_save_failed", "保存配置失败："+err.Error(), causeDetail(err))
				return
			}
			// 设置码是一次性的：落盘成功后再删除，避免保存失败把主人锁在门外。
			store.RemoveSetupCodeFile()
			store.RemoveInitialPasswordFile()
			// 锁已在 UpdateConfig 返回后释放，这里不能再 Unlock（会 fatal）。
			// 可选：监听端口（写到 port 文件，重启后生效）
			if v, ok := body["listen_port"]; ok {
				port := int(core.NumOr(v, 0))
				if port >= 1 && port <= 65535 {
					_ = os.WriteFile(filepath.Join(store.DataDir(), "port"), []byte(core.Str(port)), 0o600)
				}
			}
			user = wantUser
		} else {
			// 无论用户名是否正确都先跑完整的 KDF，避免「用户名错时短路、
			// 不计算哈希」产生的响应耗时差被用来枚举管理员账号。
			passOK := store.PasswordOK(cfg, pass)
			if user != curUser || !passOK {
				LoginFail(key)
				LoginPeerFail(ip)
				WriteErrC(w, 401, "login_invalid_credentials", "账号或密码不正确", nil)
				return
			}
		}
		loginOK(key)
		loginPeerOK(ip)
		// 老配置是明文，或仍用早期 iter-sha256：登录成功后顺手升级成标准
		// PBKDF2-HMAC-SHA256（走锁内读-改-写）。
		if store.PasswordHashNeedsUpgrade(cfg) {
			_ = store.UpdateConfig(func(c core.Obj) error {
				c["username"] = curUser
				store.SetPassword(c, pass)
				delete(c, "access_token")
				return nil
			})
		}
		// 网关模式靠 X-Trim-Userid 鉴权，不需要会话 Cookie；若签发 Path=/
		// 的 Cookie，令牌会被发往同一 NAS 主机上的其它应用，存在泄露风险。
		isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
		if !isGateway {
			tok := NewSessionToken()
			now := time.Now()
			sessMu.Lock()
			pruneSessionsLocked(now)
			trimSessionsLocked()
			sessions[tok] = session{User: user, Expire: now.Add(SessionMaxAge), LastSeen: now}
			sessMu.Unlock()
			setCookie(w, r, "ld_sess", tok, int(SessionMaxAge.Seconds()))
		}
		WriteJSON(w, 200, core.Obj{
			"ok":                   true,
			"message":              "已登录",
			"message_code":         "logged_in",
			"must_change_password": store.MustChangePassword(cfg),
		})
	})

	mux.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("ld_sess"); err == nil {
			sessMu.Lock()
			delete(sessions, c.Value)
			sessMu.Unlock()
		}
		// 与登录对称：网关模式没有签发 Cookie，也就不发清除 Cookie。
		isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
		if !isGateway {
			setCookie(w, r, "ld_sess", "", -1)
		}
		WriteJSON(w, 200, core.Obj{"ok": true})
	})

	mux.HandleFunc("/api/password", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		user := strings.TrimSpace(core.Str(body["username"]))
		pass := core.Str(body["password"])
		cfg := store.LoadConfig()
		curUser, hasAuth := store.AuthOf(cfg)
		mustChange := store.MustChangePassword(cfg)
		curPass := ""
		// 已设置管理员凭据时，改账号或改密码必须额外提供当前密码（AUTH-02）：
		// 仅凭一个有效会话不应直接升级为账号接管。
		if hasAuth {
			curPass = core.Str(body["current_password"])
			if curPass == "" {
				WriteErrC(w, http.StatusForbidden, "password_current_required", "请输入当前密码", nil)
				return
			}
			if !store.PasswordOK(cfg, curPass) {
				WriteErrC(w, http.StatusForbidden, "password_current_wrong", "当前密码不正确", nil)
				return
			}
		}
		if user == "" {
			user = curUser
		}
		if mustChange && user != curUser {
			WriteErrC(w, http.StatusBadRequest, "password_first_change_only", "首次使用只能修改密码，不能同时修改账号", nil)
			return
		}
		if e := CredentialLengthErrorC(user, pass); e != nil {
			WriteErrE(w, 400, e, "credential_invalid")
			return
		}
		if pass != "" {
			if e := PasswordPolicyErrorC(pass); e != nil {
				WriteErrE(w, 400, e, "password_policy_invalid")
				return
			}
		}
		if mustChange && pass == "" {
			WriteErrC(w, 400, "password_change_required", "首次使用必须修改初始密码", nil)
			return
		}
		if mustChange && pass == curPass {
			WriteErrC(w, 400, "password_same_as_initial", "新密码不能与初始密码相同", nil)
			return
		}
		if pass == "" && user == curUser {
			WriteErrC(w, 400, "password_nothing_changed", "没有要修改的内容", nil)
			return
		}
		if err := store.UpdateConfig(func(c core.Obj) error {
			c["username"] = user
			if pass != "" {
				store.SetPassword(c, pass)
				if mustChange {
					c["must_change_password"] = false
				}
			}
			return nil
		}); err != nil {
			WriteErrC(w, 500, "password_save_failed", "保存失败", nil)
			return
		}
		if pass != "" {
			// 初始密码一经修改就作废，不再保留明文文件。
			store.RemoveInitialPasswordFile()
		}
		credsChanged := pass != "" || user != curUser
		if credsChanged {
			// 旧密码/初始密码换来的会话必须全部失效，否则改密只是一句提示。
			sessMu.Lock()
			sessions = map[string]session{}
			sessMu.Unlock()
		}
		// 首次强制改密是「改完直接进主界面」的流程：给这次请求补一张新会话，
		// 免得用户刚改完就被自己的清空逻辑踢回登录页。网关模式靠请求头鉴权，
		// 不签发 Cookie（Path=/ 的令牌会泄露给同主机其它应用）。
		if credsChanged && mustChange {
			isGateway, _ := r.Context().Value(gatewayCtxKey{}).(bool)
			if !isGateway {
				tok := NewSessionToken()
				now := time.Now()
				sessMu.Lock()
				sessions[tok] = session{User: user, Expire: now.Add(SessionMaxAge), LastSeen: now}
				sessMu.Unlock()
				setCookie(w, r, "ld_sess", tok, int(SessionMaxAge.Seconds()))
			}
		}
		msg := "已保存，请用新账号密码重新登录"
		msgCode := "password_changed"
		if mustChange {
			msg = "初始密码已修改，正在进入主界面"
			msgCode = "password_changed_first"
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "username": user,
			"must_change_password": false, "message": msg, "message_code": msgCode})
	}))

	mux.HandleFunc("/api/config", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			cfg := store.LoadConfig()
			if GatewayViewer(r) {
				WriteJSON(w, 200, ConfigForViewer(cfg))
			} else {
				WriteJSON(w, 200, ConfigForClient(cfg))
			}
			return
		}
		// 只开放 GET / POST：此前 PUT / DELETE / PATCH 也会落进保存分支写配置。
		if r.Method != "POST" {
			WriteErrC(w, 405, "method_get_post_only", "只支持 GET / POST", nil)
			return
		}
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		if v, ok := body["music_dirs"]; ok {
			// 只校验新增/改动的目录：NAS 挂载或存储池临时离线时，已保存的目录
			// 允许保留，否则用户连 SMTP / 企业微信通知设置都改不了。离线目录
			// 会在扫描阶段由 BadRoots 拦截，不会导致半份扫描覆盖整库。
			oldDirs := map[string]bool{}
			curDirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
			// 前端设置页读取失败时会按空配置回填，保存就变成空数组把音乐目录全清了。
			// 这里兜一层：已有目录的情况下不允许提交空列表。
			if len(curDirs) > 0 && len(core.ParseStringList(v)) == 0 {
				WriteErrC(w, 400, "music_dirs_empty", "音乐目录不能为空（当前配置里有 "+fmt.Sprint(len(curDirs))+" directories）", core.Obj{"count": len(curDirs)})
				return
			}
			for _, p := range curDirs {
				oldDirs[filepath.Clean(strings.TrimSpace(p))] = true
			}
			for _, p := range core.ParseStringList(v) {
				p = strings.TrimSpace(p)
				if oldDirs[filepath.Clean(p)] {
					continue
				}
				if !store.ValidMusicDir(p) {
					WriteErrC(w, 400, "music_dir_invalid", "音乐目录不存在或不是绝对路径："+p, core.Obj{"path": p})
					return
				}
			}
		}
		patch := store.SanitizeConfigPatch(body)
		// 监听端口单独处理：写到 DataDir()/port 文件（fnOS 启动脚本从这里读），
		// 不存 config.json——端口属于部署层配置，不该混进应用配置。
		portChanged := false
		if v, ok := body["listen_port"]; ok {
			port := int(core.NumOr(v, 0))
			if port < 1 || port > 65535 {
				WriteErrC(w, 400, "port_range_invalid", "端口范围 1-65535", core.Obj{"min": 1, "max": 65535})
				return
			}
			portFile := filepath.Join(store.DataDir(), "port")
			if err := os.WriteFile(portFile, []byte(core.Str(port)), 0o600); err != nil {
				WriteErrC(w, 500, "port_write_failed", "端口写入失败："+err.Error(), core.Obj{"detail": err.Error()})
				return
			}
			portChanged = true
		}
		if len(patch) == 0 && !portChanged {
			WriteErrC(w, 400, "config_nothing_to_save", "没有可保存的设置", nil)
			return
		}
		// 锁内完成「读旧配置 → 合并补丁 → 保存」，避免并发写互相覆盖。
		// 前端设置页每次都会带上 artist_aliases，即使一个字没改；必须在锁内
		// 比较新旧值，否则每保存一次 SMTP / 标签设置都会白重建整套曲库视图。
		aliasesChanged := false
		warns, err := store.UpdateConfigWithWarnings(func(cfg core.Obj) error {
			if v, ok := patch["artist_aliases"]; ok {
				aliasesChanged = !SameStringList(v, cfg["artist_aliases"])
			}
			store.MergeObj(cfg, patch)
			return nil
		})
		if err != nil {
			WriteErrC(w, 500, "config_save_failed", "保存失败", causeDetail(err))
			return
		}
		scan.InvalidateRenameAudioCache()
		// artist_aliases 存在 config.json 里、不经过曲库版本号；真的改了才让
		// 聚合视图缓存失效，否则歌手合并结果最长 5 分钟都不会刷新。
		if aliasesChanged {
			scan.LibraryCache.Reset()
		}
		// warnings 非致命：配置已保存，但新增音乐目录当前不可写。
		// 前端直接展示目录和授权位置，避免用户以为保存后就能立刻整理入库。
		WriteJSON(w, 200, core.Obj{
			"ok": true, "warnings": warns,
			"config": ConfigForClient(store.LoadConfig()),
		})
	}))

	mux.HandleFunc("/api/artist-aliases/suggest", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
			return
		}
		// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
		// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
		j := jobs.StartArtistAliases()
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/status", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		// 统计随曲库版本缓存：轮询时不再每次都在 dbRead 读锁里跑完整遍历。
		stats := StatsSnapshot()
		running, queued := jobs.Default.List()
		last := jobs.Default.LastDoneSnapshot()
		// 不再把整份 config 塞进状态接口：里面有 access_token_hash、第三方 Cookie。
		WriteJSON(w, 200, core.Obj{"stats": stats, "running": running, "queued": queued, "job": last})
	}))

	mux.HandleFunc("/api/library", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		lib := scan.LibraryCache.Get()
		viewer := GatewayViewer(r)
		// skeleton=1：剥掉每张专辑的曲目明细，只下发「有哪些专辑」。
		// 页面首屏只用到专辑本身（名字/歌手/封面/统计），曲目等打开专辑时
		// 再用 /api/library/album?id= 单独拉。不带这个参数时保持原样，
		// 导出、第三方这类需要整份数据的调用方不受影响。
		skel := r.URL.Query().Get("skeleton") == "1"
		switch {
		case skel && viewer:
			// 骨架 + 只读访客合并处理：一次复制同时脱敏与剥离曲目。
			lib = viewerSkeleton(lib)
		case skel:
			lib = scan.Skeleton(lib)
		case viewer:
			lib = libraryForViewer(lib)
		}
		WriteJSONCacheable(w, r, 200, lib, weakETag("library", scan.LibraryCache.Revision(), boolMark(viewer), boolMark(skel), etagUser(r)))
	}))

	// 单张专辑：骨架版曲库里没有曲目，前端打开专辑时按 id 补这一张。
	// 从完整视图里取，不重算，保证和列表里的统计口径一致。
	mux.HandleFunc("/api/library/album", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			WriteErrC(w, 400, "missing_id", "缺少 id", nil)
			return
		}
		lib := scan.LibraryCache.Get()
		if GatewayViewer(r) {
			lib = libraryForViewer(lib)
		}
		al := scan.AlbumByID(lib, id)
		if al == nil {
			WriteErrC(w, 404, "album_not_found", "专辑不存在", nil)
			return
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "album": al})
	}))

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

	mux.HandleFunc("/api/tracks", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		tracks := jobs.TrackList()
		viewer := GatewayViewer(r)
		out := make([]interface{}, 0, len(tracks))
		for _, t := range tracks {
			if viewer {
				t = trackForViewer(t)
			}
			out = append(out, t)
		}
		WriteJSONCacheable(w, r, 200, core.Obj{"tracks": out}, weakETag("tracks", strconv.FormatUint(store.DataVersion(), 10), boolMark(viewer), etagUser(r)))
	}))

	mux.HandleFunc("/api/track", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		if GatewayViewer(r) {
			rec = trackForViewer(rec)
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "track": rec})
	}))

	mux.HandleFunc("/api/job", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		j := jobs.Default.Get(id)
		if j == nil {
			WriteErrC(w, 404, "job_not_found", "任务不存在", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/jobs", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		running, queued := jobs.Default.List()
		// scan_busy 是后端全局扫描槽位：别的浏览器/设备启动扫描、下载或整理时，
		// 当前页面没有对应 watcher，只有靠这个字段才能把「扫描音乐库」锁住，
		// 否则点下去就是 409。前端低频轮询它，本地任务仍走 1 秒轮询。
		WriteJSON(w, 200, core.Obj{"running": running, "queued": queued,
			"scan_busy": jobs.ScanJobBusy.Load()})
	}))

	mux.HandleFunc("/api/job/retry", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		j, err := jobs.RetryFailedJob(core.Str(body["id"]))
		if err != nil {
			WriteErrE(w, 400, err, "job_retry_failed")
			return
		}
		auditDetail(r, "重试失败项", "job_retry", j.ID, j.Title)
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/audit", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteErrC(w, 405, "method_get_only", "只支持 GET", nil)
			return
		}
		limit := int(core.NumOr(r.URL.Query().Get("limit"), 100))
		if limit < 1 || limit > 500 {
			limit = 100
		}
		WriteJSON(w, 200, core.Obj{"items": store.ListAudit(limit)})
	}))

	mux.HandleFunc("/api/job/cancel", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		j := jobs.Default.Get(core.Str(body["id"]))
		if j == nil {
			WriteErrC(w, 404, "job_not_found", "任务不存在", nil)
			return
		}
		if j.RequestCancel() {
			WriteJSON(w, 200, core.Obj{"ok": true, "message": "已请求取消，当前这一步做完就停", "message_code": "job_cancel_requested"})
		} else {
			WriteJSON(w, 200, core.Obj{"ok": false, "message": "任务已经结束", "message_code": "job_already_finished"})
		}
	}))

	mux.HandleFunc("/api/scan", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		full, _ := body["full"].(bool)
		if jobs.Default.ActiveByKind("scan") != nil || jobs.Default.ActiveByKind("auto") != nil {
			WriteErrC(w, 409, "scan_busy", "已有扫描任务在进行，等它完成后再扫", nil)
			return
		}
		j := jobs.StartScan(store.LoadDBShared(), full, "扫描曲库", core.Str(body["bi"]))
		if j == nil {
			WriteErrC(w, 409, "scan_busy", "已有扫描任务在进行，等它完成后再扫", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/fix", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		title := core.Str(body["title"])
		if title == "" {
			title = "修复歌词"
		}
		j := jobs.StartFix(body, title)
		if j == nil {
			WriteErrC(w, 409, "fix_busy", "已有修复任务在进行，等它完成后再试", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/download", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		title := core.Str(body["title"])
		if title == "" {
			title = "匹配歌词"
		}
		j := jobs.StartDownload(body, title)
		if j == nil {
			WriteErrC(w, 409, "download_busy", "已有下载任务在进行，请等待完成后再试", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/verify", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		j := jobs.StartVerify(body, "核对歌词内容")
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/fix/quick", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		j := jobs.StartQuickFix(body)
		if j == nil {
			WriteErrC(w, 409, "fix_busy", "已有修复任务在进行，等它完成后再试", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/auto", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		title := core.Str(body["title"])
		if title == "" {
			title = "全自动整理"
		}
		if jobs.AutoScrapeBusy.Load() {
			WriteErrC(w, 409, "auto_scrape_busy", "自动刮削正在运行，请稍后再试", nil)
			return
		}
		j := jobs.StartAuto(body, title)
		if j == nil {
			WriteErrC(w, 409, "auto_job_busy", "已有扫描或全自动任务在运行", nil)
			return
		}
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/auto-scrape", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			WriteJSON(w, 200, jobs.AutoScrapeSnapshot())
			return
		case http.MethodPost:
			// 触发扫描是写操作：必须是 POST 且管理员（GET 只读状态，不受此限制）。
			if !RequireWrite(w, r) {
				return
			}
			// 继续走下面的触发逻辑。
		default:
			w.Header().Set("Allow", "GET, POST")
			WriteErrC(w, http.StatusMethodNotAllowed, "method_get_post_only", "该接口只支持 GET / POST", nil)
			return
		}
		// 「立即检查新增/变更」是远程挂载/网盘没有 inotify 时的人工补漏入口，
		// 不应被自动刮削总开关挡住；是否自动处理仍由 RunAutoScrapeCycle 内部
		// 的下载/修复选项决定。
		if jobs.Default.ActiveByKind("scan") != nil || jobs.Default.ActiveByKind("auto") != nil || jobs.Default.ActiveByKind("download") != nil {
			WriteErrC(w, 409, "auto_cycle_busy", "已有扫描、自动或下载任务在运行", nil)
			return
		}
		if !jobs.AutoScrapeBusy.CompareAndSwap(false, true) {
			WriteErrC(w, 409, "auto_cycle_busy", "已有扫描、自动或下载任务在运行", nil)
			return
		}
		go func() {
			defer func() { jobs.AutoScrapeBusy.Store(false) }()
			jobs.RunAutoScrapeCycle()
		}()
		WriteJSON(w, 200, core.Obj{"ok": true, "message": "已开始检查新增/变更曲目",
			"message_code": "autoscrape_started"})
	}))

	mux.HandleFunc("/api/notify/test", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfg := store.LoadConfig()
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		// 允许用当前表单里的值直接测试，不必先保存；凭据留空仍沿用已保存的值
		// （sanitizeConfigPatch 现在不会把空的只写字段放进 patch）。
		if raw, ok := body["notify"].(core.Obj); ok && len(raw) > 0 {
			patch := store.SanitizeConfigPatch(core.Obj{"notify": raw})
			cfg = store.MergeObj(cfg, patch)
		}
		// channel=email/wecom 时只测指定通道；不传则保持旧行为，两个通道都按启用状态测试。
		WriteJSON(w, 200, notify.SendNotifyTest(cfg, core.Str(body["channel"])))
	}))

	mux.HandleFunc("/api/candidates", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// 多源检索 + 逐条拉正文耗时长，改为后台任务：接口秒回 job 快照，
		// 结果通过 /api/job 的 summary 返回，避免飞牛网关超时（504）。
		req := core.Obj{"track_id": q.Get("track_id")}
		for _, k := range []string{"title", "artist", "album"} {
			if v := q.Get(k); v != "" {
				req[k] = v
			}
		}
		j := jobs.StartCandidates(req, "检索歌词候选")
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/candidates/save", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		id := core.Str(body["track_id"])
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		base := core.CopyObj(rec)
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目音频或歌词路径不在音乐目录内，已拒绝写入", nil)
			return
		}
		choice, _ := body["choice"].(core.Obj)
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		src := core.Str(choice["source"])
		cid := core.Str(choice["id"])
		cfg := store.LoadConfig()
		lyricOpt := core.LyricOptionsFromReq(body)
		cfg["bi"] = lyricOpt.Bi
		var hit *core.Candidate
		if text := core.Str(choice["text"]); text != "" {
			// 前端已带回选中候选的完整正文：不再检索第二次（平台限流时原实现会 404 / 任务失败）
			hit = &core.Candidate{Source: src, ID: cid, Text: text}
		} else {
			cands := provider.SearchAll(rec, cfg, 5)
			for i := range cands {
				if cands[i].Source == src && cands[i].ID == cid {
					hit = &cands[i]
					break
				}
			}
			if hit == nil {
				for i := range cands {
					if cands[i].Source == src && core.Str(choice["title"]) != "" && cands[i].Title == core.Str(choice["title"]) {
						hit = &cands[i]
						break
					}
				}
			}
		}
		if hit == nil {
			WriteErrC(w, 404, "candidate_expired", "这份候选已经失效，请重新检索", nil)
			return
		}
		j := jobs.NewJob("写入歌词", "save")
		// 单曲写入只有一步：显式给 total，避免前端进度条长期为 0%。
		j.SetTotal(1)
		hitCopy := *hit
		jobs.Default.Submit(j, func(j *jobs.Job) {
			path, lines, err := fix.SaveLyricWithOptions(rec, hitCopy.Text, dryRun, lyricOpt)
			if err != nil {
				// 与 1.8.38 Python 版一致：候选只有说明文字、没有时间轴时，不报任务失败，
				// 按纯音乐处理（标记 + 写占位歌词），避免用户点“使用这份歌词”只看到失败。
				if !core.ParseText(hitCopy.Text).HasTimeline && strings.Contains(err.Error(), "没有时间轴") {
					ok, code, msg, params := fix.SetFlag(rec, "instrumental", true, dryRun)
					if !dryRun {
						fresh := jobs.RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
						if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
							j.LogP("error", "占位歌词已写入，但曲库保存失败："+err.Error(), "lrc_placeholder_db_save_failed", core.Obj{"detail": err.Error()})
							j.SetSummary(core.Obj{"error": "占位歌词已写入，但曲库保存失败"})
							j.SetStatus("error")
							return
						}
					}
					// 阶段/日志/结果都带稳定 code：SetFlag 的 code 决定语义（占位歌词写入失败、
					// 新建或替换），前端按 code 本地化；中文 msg 只作旧客户端兜底。
					logCode := "lrc_no_timeline_instrumental"
					if !ok || code == "flag_instrumental_placeholder_failed" {
						logCode = "inst_write_failed"
					}
					j.LogP("warn", fmt.Sprintf("%s：%s", core.Str(rec["name"]), msg), logCode,
						core.Obj{"name": core.Str(rec["name"])})
					j.SetSummary(core.Obj{"applied": []interface{}{core.Obj{
						"id": id, "name": core.Str(rec["name"]),
						// details 是中文兜底（旧前端）；带 reason_code 时新前端按码本地化。
						"details":     "候选没有时间轴，已按纯音乐处理",
						"reason_code": code, "reason_params": params}}})
					j.Tick(1, "")
					j.SetStageC("完成", "候选没有时间轴，已按纯音乐处理", "lrc_no_timeline_instrumental", core.Obj{})
					j.SetStatus("done")
					return
				}
				j.Logf("error", err.Error())
				j.SetStatus("error")
				return
			}
			j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行", core.Str(rec["name"]), hitCopy.Source, lines), "lrc_written", core.Obj{"name": core.Str(rec["name"]), "source": hitCopy.Source, "lines": lines})
			if !dryRun {
				rec["lrc_path"] = path
				rec["lrc_name"] = filepath.Base(path)
				fresh := jobs.RecheckTrack(rec, path, cfg)
				if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
					j.LogP("error", "歌词文件已写入，但曲库保存失败："+err.Error(), "lrc_db_save_failed", core.Obj{"detail": err.Error()})
					j.SetSummary(core.Obj{"error": "歌词文件已写入，但曲库保存失败"})
					j.SetStatus("error")
					return
				}
			}
			j.SetSummary(core.Obj{"applied": []interface{}{core.Obj{"id": id, "name": core.Str(rec["name"]),
				"details": fmt.Sprintf("%s → %d 行", hitCopy.Source, lines)}}})
			j.Tick(1, "")
			j.SetStage("完成", fmt.Sprintf("已写入 %d 行", lines))
			j.SetStatus("done")
		})
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/preview", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track_id")
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
			return
		}
		if !TrackACLAllows(r, rec) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return
		}
		text, enc, needs := "", "", false
		if p := core.Str(rec["lrc_path"]); p != "" {
			if raw, err := os.ReadFile(p); err == nil { // #nosec G304 G703 -- 上面已用 TrackLrcPathOK 校验路径在授权音乐目录内
				info := core.DetectEncoding(raw)
				text, enc, needs = info.Text, info.Encoding, info.NeedsConvert
			}
		}
		WriteJSON(w, 200, core.Obj{"track": core.Obj{"name": core.Str(rec["name"]), "title": core.Str(rec["title"])},
			"lrc": text, "lrc_info": core.Obj{"encoding": enc, "needs_convert": needs}})
	}))

	mux.HandleFunc("/api/lrc/edit", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track_id")
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
			return
		}
		if !TrackACLAllows(r, rec) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return
		}
		path := core.Str(rec["lrc_path"])
		text := ""
		info := core.Obj{"encoding": "", "needs_convert": false}
		if path != "" {
			if raw, err := os.ReadFile(path); err == nil { // #nosec G304 G703 -- 入库路径由 TrackLrcPathOK 校验在授权音乐目录内
				di := core.DetectEncoding(raw)
				text = di.Text
				info = core.Obj{"encoding": di.Encoding, "needs_convert": di.NeedsConvert}
			}
		}
		badLines := 0
		var samples []interface{}
		for i, ln := range strings.Split(text, "\n") {
			if strings.ContainsRune(ln, '\ufffd') {
				badLines++
				if len(samples) < 20 {
					samples = append(samples, core.Obj{"line": i + 1, "text": ln})
				}
			}
		}
		lines := len(core.ParseText(text).Entries)
		resp := core.Obj{"track": core.Obj{"name": core.Str(rec["name"])}, "text": text, "path": path,
			"lrc_info": info, "stats": core.Obj{"lines": lines, "bad_lines": badLines, "bad_samples": samples}}
		if GatewayViewer(r) {
			delete(resp, "path")
		}
		WriteJSON(w, 200, resp)
	}))

	mux.HandleFunc("/api/lrc/save", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		id := core.Str(body["id"])
		text := core.Str(body["text"])
		dryRun := true
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		base := core.CopyObj(rec)
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
			return
		}
		text = core.NormalizeText(text)
		target := core.Str(rec["lrc_path"])
		if target == "" {
			stem := strings.TrimSuffix(filepath.Base(core.Str(rec["path"])), filepath.Ext(core.Str(rec["path"])))
			target = filepath.Join(filepath.Dir(core.Str(rec["path"])), stem+".lrc")
		}
		lines := len(core.ParseText(text).Entries)
		if !dryRun {
			// 同一个 .lrc 被两个请求/任务同时保存时会互相覆盖；写盘 + 复检 + 落库
			// 全程按目标路径串行，和 writeAudioTagsWithCover 用的是同一把路径锁。
			unlock := store.LockPath(target)
			defer unlock()
			if err := fix.WriteTextVerified(target, text); err != nil {
				WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
				return
			}
			rec["lrc_path"] = target
			rec["lrc_name"] = filepath.Base(target)
			rec["edited_at"] = time.Now().Unix()
			fresh := jobs.RecheckTrack(rec, target, store.LoadConfig())
			fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
			if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
				WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
				return
			}
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "message": "歌词已保存", "message_code": "lyrics_saved", "lines": lines,
			"bytes": len([]byte(text)), "path": target})
	}))

	mux.HandleFunc("/api/lrc/offset", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		offsetValue, ok := body["offset_ms"].(float64)
		if !ok || offsetValue < -3600000 || offsetValue > 3600000 || offsetValue != float64(int(offsetValue)) {
			WriteErrC(w, 400, "lyrics_offset_invalid", "offset_ms 必须是 -3600000 到 3600000 之间的整数", nil)
			return
		}
		rec := jobs.TrackByID(core.Str(body["id"]))
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		base := core.CopyObj(rec)
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
			return
		}
		target := core.Str(rec["lrc_path"])
		if target == "" {
			WriteErrC(w, 400, "track_lyrics_missing", "这首曲目还没有可调整的歌词文件", nil)
			return
		}
		offsetMS := int(offsetValue)
		unlock := store.LockPath(target)
		defer unlock()
		raw, err := os.ReadFile(target) // #nosec G304 G703 -- 前面 TrackLrcPathOK(rec) 已校验歌词路径在授权音乐目录内
		if err != nil {
			err = core.NewDetailError("lrc_read_io", err, core.Obj{"path": filepath.Base(target), "detail": err.Error()})
			WriteErrC(w, 500, "lyrics_read_failed", "读取歌词失败："+err.Error(), causeDetail(err))
			return
		}
		text := core.SetLRCOffset(core.DetectEncoding(raw).Text, offsetMS)
		if err := fix.WriteTextVerified(target, text); err != nil {
			WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
			return
		}
		rec["edited_at"] = time.Now().Unix()
		fresh := jobs.RecheckTrack(rec, target, store.LoadConfig())
		fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
		if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
			WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
			return
		}
		sec := float64(offsetMS) / 1000
		sign := ""
		if sec > 0 {
			sign = "+"
		}
		offLabel := fmt.Sprintf("%s%.1f", sign, sec)
		WriteJSON(w, 200, core.Obj{"ok": true, "message": "整体偏移已保存（" + offLabel + " 秒）",
			"message_code": "lyrics_offset_saved", "message_params": core.Obj{"offset": offLabel},
			"offset_ms": offsetMS,
			"lines":     len(core.ParseText(text).Entries), "path": target})
	}))

	mux.HandleFunc("/api/lyrics", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track")
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		// 与 1.8.38 app.py 的 _track_or_err 一致：只允许曲库里的音乐目录内文件
		if !jobs.TrackLrcPathOK(rec) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
			return
		}
		if !aclAllows(r, core.Str(rec["path"])) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return
		}
		p := core.Str(rec["lrc_path"])
		text, enc := "", ""
		if p != "" {
			if b, err := os.ReadFile(p); err == nil { // #nosec G304 G703 -- p 来自已入库 rec，上面已校验音乐目录边界
				di := core.DetectEncoding(b)
				text, enc = di.Text, di.Encoding
			}
		}
		parsed := core.ParseText(text)
		var plain []interface{}
		for _, e := range parsed.Entries {
			plain = append(plain, core.Obj{"t": e.Start, "text": e.Text})
		}
		// 双语交错：同一时间戳的两行并成一条（英文在上、中文在下）
		merged := MergeSameTimeForPlay(parsed.Entries)
		lines := merged
		meta := core.Obj{}
		for k, v := range parsed.Meta {
			meta[k] = v
		}
		audio := probeStream(core.Str(rec["path"]))
		play := core.Obj{"sample_rate": audio["sample_rate"], "bits": audio["bits"],
			"channels": audio["channels"], "fix": false, "transcode": false}
		isFlac := strings.EqualFold(filepath.Ext(core.Str(rec["path"])), ".flac")
		if isFlac && FlacBadPicture(core.Str(rec["path"])) {
			play["fix"] = true
		}
		isDSD := strings.EqualFold(filepath.Ext(core.Str(rec["path"])), ".dsf") ||
			strings.EqualFold(filepath.Ext(core.Str(rec["path"])), ".dff")
		if isDSD {
			play["dsd"] = true
			if findFFmpeg() == "" {
				play["ffmpeg_missing"] = true
			} else {
				play["transcode"] = true
			}
		} else if NeedsTranscode(audio) && findFFmpeg() != "" {
			play["transcode"] = true
		}
		biCount := 0
		for _, l := range lines {
			if o, ok := l.(core.Obj); ok && strings.Contains(core.Str(o["text"]), "\n") {
				biCount++
			}
		}
		rawOut := text
		if len([]rune(rawOut)) > 3000 {
			rawOut = string([]rune(rawOut)[:3000])
		}
		dur, _ := rec["duration"].(float64)
		WriteJSON(w, 200, core.Obj{"lines": lines, "plain": plain, "encoding": enc, "raw": rawOut,
			"bilingual": biCount, "meta": meta, "duration": dur, "play": play,
			"track": core.Str(rec["name"])})
	}))

	// 库内 path 失效时的按文件名重新定位：文件被移动/重命名后，库里的旧 path
	// stat 会失败（试听 404）。按文件名（繁简归一）在音乐目录内找唯一同名音频，
	// 找到就用它播放，省去用户整库重扫。索引 5 分钟缓存，只在首次 404 时构建。
	var audioRelocate struct {
		sync.Mutex
		at     time.Time
		dirKey string
		byName map[string][]string
	}
	// 建/刷新音频文件名索引（5 分钟缓存，只在首次路径失效时才真正遍历）。
	ensureAudioIndex := func(dirs []string) {
		key := strings.Join(dirs, "\x00")
		audioRelocate.Lock()
		defer audioRelocate.Unlock()
		if audioRelocate.byName != nil && audioRelocate.dirKey == key && time.Since(audioRelocate.at) <= audioRelocateIndexTTL {
			return
		}
		idx := map[string][]string{}
		for _, d := range dirs {
			if strings.TrimSpace(d) == "" {
				continue
			}
			walkRoot, werr := store.ResolveWalkRoot(d)
			if werr != nil {
				continue
			}
			logicalRoot := filepath.Clean(d)
			_ = filepath.Walk(walkRoot, func(p string, info os.FileInfo, walkErr error) error {
				if walkErr != nil || info == nil || info.IsDir() {
					return nil
				}
				lp := p
				if walkRoot != logicalRoot && strings.HasPrefix(p, walkRoot+string(os.PathSeparator)) {
					lp = logicalRoot + p[len(walkRoot):]
				}
				ext := strings.ToLower(filepath.Ext(lp))
				// 主名单统一从能力表派生；.aac 只在重命名索引里作为历史格式保留。
				if store.IsAudioExt(ext) || tagio.CapsFor(ext).Read || ext == ".aac" {
					k := strings.ToLower(core.ToSimplified(info.Name()))
					idx[k] = append(idx[k], lp)
				}
				return nil
			})
		}
		audioRelocate.byName, audioRelocate.dirKey, audioRelocate.at = idx, key, time.Now()
	}

	// 库内 path 失效时按文件名重新定位同名文件。多份同名（同一首歌在多张专辑）
	// 时用库里的 album_dir 消歧，优先选父目录匹配的那个；都不匹配返回空避免播错歌。
	relocateAudioPath := func(name, albumDir string, dirs []string) string {
		name = strings.ToLower(core.ToSimplified(strings.TrimSpace(name)))
		if name == "" || len(dirs) == 0 {
			return ""
		}
		ensureAudioIndex(dirs)
		audioRelocate.Lock()
		hits := append([]string(nil), audioRelocate.byName[name]...)
		audioRelocate.Unlock()
		if len(hits) == 0 {
			return ""
		}
		if len(hits) == 1 {
			return hits[0]
		}
		return pickRelocated(hits, albumDir)
	}

	mux.HandleFunc("/api/audio", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("track")
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		path := core.Str(rec["path"])
		conf := store.LoadConfig()
		dirs := core.ParseStringList(conf["music_dirs"])
		if !safeInside(path, dirs) {
			WriteErrC(w, 403, "track_path_outside_library", "曲目路径不在音乐目录内", nil)
			return
		}
		// 按当前使用用户的 uid 校验路径权限（官方要求，失败时降级放行）。
		if !aclAllows(r, path) {
			WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
			return
		}
		fi, err := os.Stat(path) // #nosec G703 -- 上面 safeInside(path, music_dirs) 已校验授权音乐目录
		if err != nil && !os.IsPermission(err) {
			// 库里旧路径失效：按文件名在音乐目录内重新定位同名文件，用专辑目录消歧。
			if moved := relocateAudioPath(core.Str(rec["name"]), core.Str(rec["album_dir"]), dirs); moved != "" && moved != path {
				// 自愈后的新路径必须按当前用户复查 ACL：旧路径通过校验不代表
				// 同名文件的新位置也有权限，直接播放会越权访问别的目录。
				if !relocateAllowed(r, moved) {
					WriteErrC(w, 403, "track_access_denied", "当前用户无权访问重新定位后的曲目", nil)
					return
				}
				Logf("INFO", "Playback path self-heal: "+path+" -> "+moved)
				path = moved
				fi, err = os.Stat(path) // #nosec G703 -- moved 来自音乐目录内遍历结果
			}
		}
		if err != nil {
			diag := diagnoseStatFailure(path)
			if os.IsPermission(err) || strings.Contains(diag, "权限") {
				WriteErrC(w, 403, "audio_read_denied", "应用账号无权读取该音频文件："+diag+"。请在飞牛「设置 → 应用 → 乐库医生 → 访问权限」添加该音乐目录，然后重启应用", core.Obj{"path": path})
			} else {
				WriteErrC(w, 404, "audio_path_stale", "音频文件不存在（库内路径已失效）："+diag+"。若文件仍在音乐目录，请重新扫描一次以更新路径", core.Obj{"path": path})
			}
			return
		}
		if fi.IsDir() {
			WriteErrC(w, 404, "audio_is_directory", "音频文件不存在（库内路径指向目录）："+filepath.Base(path), core.Obj{"name": filepath.Base(path)})
			return
		}
		ServeAudio(w, r, rec, path)
	}))

	// 目录访问体检：只返回用户手动触发过的全库体检结果，绝不自动探测。
	// 没体检过时 probed=false，前端显示「未体检」，不默认给全库打绿勾。
	// 只读访客不能看：结果含音乐目录的绝对路径，且排错是管理员职责。
	mux.HandleFunc("/api/dirprobe", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
			return
		}
		// 一次拿到 results + at + running：三者分开读时，体检完成或清理的瞬间
		// 会出现「未体检 + 已有结果」或「空结果 + 有时间」，前端会停止轮询或显示旧结果。
		results, at, running := store.DirProbeSnapshot(dirProbeFailedJSONCap)
		// pending 的目录检查结果只在真正渲染体检区的请求里消费：
		// refreshDirProbe 启动前也会 GET 一次状态，若无条件消费，提示会被吞掉。
		var warns []string
		if r.URL.Query().Get("consume_warnings") == "1" {
			warns = store.TakePendingDirWarnings()
		}
		// 每个根只回传前 200 条失败目录，避免整库只读时 JSON 体积失控；
		// 真实总数和截断标记一起返回，完整清单走 /api/dirprobe/failed。
		WriteJSON(w, 200, core.Obj{
			"results":  results,
			"at":       at.Format("2006-01-02 15:04:05"),
			"probed":   !at.IsZero() || len(results) > 0,
			"running":  running,
			"checked":  store.DirProbeChecked(),
			"warnings": warns,
		})
	}))

	// 完整失败目录清单（纯文本下载）。体检结果里被截断的部分只能从这里拿到；
	// 内容包含完整文件系统路径，和 /api/dirprobe 一样拒绝只读访客。
	mux.HandleFunc("/api/dirprobe/failed", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能查看目录权限体检", nil)
			return
		}
		if r.Method != http.MethodGet {
			WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
			return
		}
		var b strings.Builder
		total := 0
		for _, p := range store.DirProbeResults() {
			if len(p.Failed) == 0 {
				continue
			}
			fmt.Fprintf(&b, "== %s（%d 个失败目录，体检时间 %s）==\n", p.Dir, len(p.Failed), p.At)
			for _, f := range p.Failed {
				b.WriteString(f.Dir)
				if f.Reason != "" {
					b.WriteString("  —  " + f.Reason)
				}
				b.WriteString("\n")
			}
			b.WriteString("\n")
			total += len(p.Failed)
		}
		if total == 0 {
			b.WriteString("没有失败目录。\n")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="dirprobe-failed.txt"`)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(b.String()))
	}))

	// 最近一次扫描的完整诊断清单（纯文本下载）。任务 summary 里的 skipped_dirs
	// 只保留前 200 条，被截断的跳过目录、可疑空根和不可访问的音乐根只能从这里
	// 拿到。内容包含完整文件系统路径，和目录体检一样拒绝只读访客。
	mux.HandleFunc("/api/scan/skipped", RequireAuth(handleScanSkipped))

	// 手动全库体检：后台遍历所有音乐目录（会唤醒磁盘），不设目录上限。
	// 已有一轮在跑时 TryLock 会被拒绝，返回 already_running，不让用户误以为已触发。
	mux.HandleFunc("/api/dirprobe/refresh", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
			return
		}
		if r.Method != http.MethodPost {
			WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
			return
		}
		started := store.StartDirProbe()
		WriteJSON(w, 200, core.Obj{"ok": true, "already_running": !started})
	}))

	// 取消正在进行的全库体检：保留上一次的完整结果，不写入半份结论。
	mux.HandleFunc("/api/dirprobe/cancel", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
			return
		}
		if r.Method != http.MethodPost {
			WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
			return
		}
		store.CancelDirProbe()
		WriteJSON(w, 200, core.Obj{"ok": true})
	}))

	// Diagnostics: 打开 http://NAS:8899/api/diag/audio?track=<id> 看试听管线断在哪一步。
	// 逐段返回：曲目是否存在、库里的 path、stat 结果、是否在音乐目录、ACL、
	// 封面/转码判定与缓存路径、最终能否 os.Open。定位「试听 404」用。
	mux.HandleFunc("/api/diag/audio", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
			return
		}
		id := r.URL.Query().Get("track")
		out := core.Obj{"track_id": id}
		rec := jobs.TrackByID(id)
		if rec == nil {
			out["step"] = "track_missing"
			WriteJSON(w, 200, out)
			return
		}
		path := core.Str(rec["path"])
		out["name"] = core.Str(rec["name"])
		out["path"] = path
		out["lrc_path"] = core.Str(rec["lrc_path"])
		conf := store.LoadConfig()
		dirs := core.ParseStringList(conf["music_dirs"])
		out["music_dirs"] = dirs
		out["safe_inside"] = safeInside(path, dirs)
		out["acl_allows"] = aclAllows(r, path)
		fi, err := os.Stat(path) // #nosec G703 -- path 来自 jobs.TrackByID 的曲库记录，非请求可控
		if err != nil {
			out["step"] = "stat_failed"
			out["stat_error"] = err.Error()
			out["diagnosis"] = diagnoseStatFailure(path)
			WriteJSON(w, 200, out)
			return
		}
		out["stat_ok"] = true
		out["size"] = fi.Size()
		out["is_dir"] = fi.IsDir()
		out["ext"] = strings.ToLower(filepath.Ext(path))
		// stat 成功但 open 失败时，最常见的根因是「飞牛应用账号」与「文件属主」
		// 不是同一个 Unix 用户：stat 只需要目录 x 权限，open 读内容需要文件 r 权限。
		// 把进程 uid/gid 和文件 uid/gid/权限位一起带回前端，一眼就能区分是
		// 当前用户 ACL、路径失效，还是应用账号 OS 权限不足。
		puid, pgid := processIDs()
		fuid, fgid := fileIDs(fi)
		out["process_uid"] = puid
		out["process_gid"] = pgid
		out["file_uid"] = fuid
		out["file_gid"] = fgid
		out["file_mode"] = fi.Mode().String()
		info := probeStream(path)
		out["probe"] = info
		out["needs_transcode"] = NeedsTranscode(info)
		out["flac_bad_picture"] = strings.EqualFold(filepath.Ext(path), ".flac") && FlacBadPicture(path)
		playPath := path
		if strings.EqualFold(filepath.Ext(path), ".flac") && FlacBadPicture(path) {
			if fixed := flacFixCache(path); fixed != "" {
				playPath = fixed
				out["flac_fix_cache"] = fixed
			} else {
				out["step"] = "flac_fix_failed"
				WriteJSON(w, 200, out)
				return
			}
		}
		f, err := os.Open(playPath) // #nosec G304 G703 -- 诊断只读，路径来自库记录
		if err != nil {
			out["step"] = "open_failed"
			out["open_path"] = playPath
			out["open_error"] = err.Error()
			WriteJSON(w, 200, out)
			return
		}
		_ = f.Close()
		out["step"] = "ok"
		out["open_path"] = playPath
		WriteJSON(w, 200, out)
	}))

	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		var tracks []core.Obj
		store.DbRead(func(db core.Obj) {
			all := store.DbTracks(db)
			for _, v := range all {
				if t, ok := v.(core.Obj); ok {
					tracks = append(tracks, t)
				}
			}
		})
		fmt.Fprintf(w, "tracks total: %d\n", len(tracks))

		// Check album_dir field
		noDir := 0
		hasDir := 0
		hasEmbeddedPath := 0
		hasOldEmbedded := 0
		for _, t := range tracks {
			if core.Str(t["album_dir"]) != "" {
				hasDir++
			} else {
				noDir++
			}
			if core.Str(t["cover_embedded_path"]) != "" {
				hasEmbeddedPath++
			}
			if v, ok := t["cover_embedded"]; ok {
				switch v.(type) {
				case string:
					hasOldEmbedded++
				case []byte, []interface{}:
					hasOldEmbedded++
				}
			}
		}
		fmt.Fprintf(w, "with album_dir: %d  (empty: %d)\n", hasDir, noDir)
		fmt.Fprintf(w, "with cover_embedded_path: %d\n", hasEmbeddedPath)
		fmt.Fprintf(w, "with old cover_embedded: %d\n", hasOldEmbedded)

		// Group by album, print first 15
		byAlbum := map[string][]core.Obj{}
		for _, t := range tracks {
			aid := core.Str(t["album_id"])
			if aid != "" {
				byAlbum[aid] = append(byAlbum[aid], t)
			}
		}
		fmt.Fprintf(w, "unique albums: %d\n\n", len(byAlbum))

		n := 0
		for aid, ts := range byAlbum {
			if n >= 15 {
				break
			}
			first := ts[0]
			dir := core.Str(first["album_dir"])
			single, _ := first["is_single"].(bool)
			if !single && len(ts) == 1 && strings.TrimSpace(core.Str(first["album_artist_tag"])) == "" {
				single = true
			}
			top := !single
			var findCv, embCv, finalCv string
			if dir == "" {
				findCv = "(album_dir empty)"
			} else {
				findCv = scan.FindCover(dir, top)
				if findCv == "" {
					findCv = "(not found)"
				}
			}
			embCv = scan.CoverFromEmbedded(ts)
			if embCv == "" {
				embCv = "(not found)"
			}
			finalCv = scan.CoverURL(aid, dir, top, ts)
			if finalCv == "" {
				finalCv = "(EMPTY — 这就是问题！)"
			}
			// ID 通常是 hash，但诊断接口要对任何数据都安全：短 ID/非 ASCII 时
			// 直接切片会 panic 或切出半个 UTF-8 字符，用 rune 安全截断。
			shortID := aid
			rs := []rune(aid)
			if len(rs) > 8 {
				shortID = string(rs[:8])
			}
			fmt.Fprintf(w, "ALBUM %s  single=%v top=%v\n", shortID, single, top)
			fmt.Fprintf(w, "  dir      = %s\n", dir)
			fmt.Fprintf(w, "  scan.FindCover= %s\n", findCv)
			fmt.Fprintf(w, "  embedded = %s\n", embCv)
			fmt.Fprintf(w, "  FINAL    = %s\n\n", finalCv)
			n++
		}
	}))

	mux.HandleFunc("/api/track/cover", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		trackID := r.URL.Query().Get("track_id")
		if trackID == "" {
			http.NotFound(w, r)
			return
		}
		var albumID, trackPath string
		for _, t := range jobs.TrackList() {
			if core.Str(t["id"]) != trackID {
				continue
			}
			albumID = core.Str(t["album_id"])
			trackPath = core.Str(t["path"])
			// 内容寻址封面优先：直接按哈希读缓存，不重建视图、不逐首查目录。
			if h := scan.CoverHashOfTrack(t); h != "" {
				if !aclAllows(r, trackPath) {
					WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
					return
				}
				if media.ServeCoverHash(w, r, h) {
					return
				}
				// 缓存文件丢了（GC 竞态/误删/恢复备份缺 data/covers）：不能直接 404，
				// 继续尝试这首曲目自己的 cover_embedded_path，再走专辑封面兜底。
				// 旧库字段不一致时只有 hash 失效、路径仍可用的情形只能在这里兜住。
			}
			if p := core.Str(t["cover_embedded_path"]); p != "" {
				// 官方要求：返回预览内容前按当前使用用户校验路径权限。
				// 列表缩略图走的就是这个接口，漏掉这里等于整条 ACL 被绕过。
				if !aclAllows(r, trackPath) {
					WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
					return
				}
				if media.ServeCover(w, r, p) {
					return
				}
				// 文件在查库之后被删/读不出：继续往下走专辑封面兜底。
			}
			break
		}
		if albumID == "" {
			http.NotFound(w, r)
			return
		}
		// 没有这首自己的内嵌封面时，回落到所属专辑封面。
		// 用 DB 索引而不是 LibraryCache：扫描刚结束、缓存被 Reset 时也能兜底。
		dir, single, ok := scan.AlbumCoverLocator(albumID)
		if !ok {
			http.NotFound(w, r)
			return
		}
		// album_dir 为空说明这条记录本身不完整（正常扫描一定写入专辑目录），
		// 此时既没法扫目录、也没法做 ACL 校验：直接 404，不能拿空路径绕过目录权限。
		if dir == "" {
			http.NotFound(w, r)
			return
		}
		if !aclAllows(r, dir) {
			WriteErrC(w, 403, "album_access_denied", "当前用户无权访问该专辑", nil)
			return
		}
		if cover := scan.FindCover(dir, !single); cover != "" && media.ServeCover(w, r, cover) {
			return
		}
		if cover := scan.CoverEmbeddedForAlbumID(albumID); cover != "" && media.ServeCover(w, r, cover) {
			return
		}
		http.NotFound(w, r)
	}))

	mux.HandleFunc("/api/cover", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		albumID := r.URL.Query().Get("album")
		// 只按 album id 查 tracks 索引取目录，不再为一张封面构建整份曲库视图：
		// 缓存 Reset 后浏览器并发拉几十张封面，以前每个请求都会全量重建一次视图。
		dir, single, ok := scan.AlbumCoverLocator(albumID)
		if !ok {
			http.NotFound(w, r)
			return
		}
		// album_dir 为空属于脏数据：不能拿空串跳过 ACL 去发缓存封面。
		if dir == "" {
			http.NotFound(w, r)
			return
		}
		if !aclAllows(r, dir) {
			WriteErrC(w, 403, "album_access_denied", "当前用户无权访问该专辑", nil)
			return
		}
		if cover := scan.FindCover(dir, !single); cover != "" && media.ServeCover(w, r, cover) {
			return
		}
		// 目录里没有封面文件，或 FindCover 之后文件刚好被删/读不出：继续走
		// album → cover_hash → 内嵌封面，不能把一次 404 当成最终结果。
		if hash := scan.AlbumCoverHash(albumID); hash != "" {
			if media.ServeCoverHash(w, r, hash) {
				return
			}
		}
		// 老库没有 cover_hash：兜底从音频文件内嵌封面读取并补写缓存。
		if cover := scan.CoverEmbeddedForAlbumID(albumID); cover != "" && media.ServeCover(w, r, cover) {
			return
		}
		http.NotFound(w, r)
	}))

	mux.HandleFunc("/api/report", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		rows := [][]string{{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"}}
		lib := scan.LibraryCache.Get()
		// 缓存为空 / builder 未注入时 albums 可能是 nil，直接断言会 panic。
		albums, _ := lib["albums"].([]core.Obj)
		for _, al := range albums {
			tracks, _ := al["tracks"].([]interface{})
			for _, tv := range tracks {
				t, ok := tv.(core.Obj)
				if !ok {
					continue
				}
				var codes, details []string
				if iss, ok := t["issues"].([]interface{}); ok {
					for _, iv := range iss {
						if i, ok := iv.(core.Obj); ok {
							codes = append(codes, core.Str(i["label"]))
							details = append(details, core.Str(i["detail"]))
						}
					}
				}
				rows = append(rows, []string{core.Str(t["name"]), core.Str(al["name"]), core.Str(t["status"]),
					strings.Join(codes, " / "), strings.Join(details, "；"), core.Str(t["lrc_name"])})
			}
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
		_, _ = w.Write([]byte("\xEF\xBB\xBF"))
		for _, r := range rows {
			for i := range r {
				r[i] = CSVCell(r[i])
			}
			_, _ = w.Write([]byte(strings.Join(r, ",") + "\n"))
		}
	}))

	mux.HandleFunc("/api/logs", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(store.LogFile())
		if err != nil {
			WriteJSON(w, 200, core.Obj{"text": ""})
			return
		}
		lines := strings.Split(string(b), "\n")
		if len(lines) > 400 {
			lines = lines[len(lines)-400:]
		}
		WriteJSON(w, 200, core.Obj{"text": strings.Join(lines, "\n")})
	}))

	mux.HandleFunc("/api/cache", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		files, size := PlayCacheStats()
		nf, nb, lf, lb, coverFileErrs, coverDirErr := media.CoverStoreStats()
		coverErrText := ""
		switch {
		case coverDirErr != nil:
			// 不把原始错误串下发（会带 data/covers 等本地路径），详情只进日志。
			coverErrText = "封面缓存目录不可读，详见服务端日志"
		case coverFileErrs > 0:
			// 目录本身可读，只是个别缓存文件 Info() 失败：不能误报成“目录不可读”。
			coverErrText = "部分缓存文件读取失败，详见服务端日志"
		}
		WriteJSON(w, 200, core.Obj{
			"files": files, "bytes": size, "dir": "playcache",
			"cover_files": nf, "cover_bytes": nb,
			// 旧版嵌入封面 + 专辑目录派生缩略图（均可重建，不是音乐文件）。
			"cover_legacy_files": lf, "cover_legacy_bytes": lb,
			// 目录读不了时计数为 0 不代表空缓存：前端要显示错误并保留清理按钮。
			"cover_readable":      coverDirErr == nil,
			"cover_file_errors":   coverFileErrs,
			"cover_stats_error":   coverErrText,
			"cover_limit_bytes":   scan.CoverCacheLimitBytes(),
			"cover_limit_is_soft": true, // 软上限：只回收无引用旧图，被引用的封面不会删
			// job_busy 与 /api/cover/gc 的互斥标志完全一致：前端据此禁用
			// 「清理封面缓存」按钮，不需要自己维护一份任务类型清单。
			"job_busy": jobs.ScanJobBusy.Load(),
		})
	}))

	// 手动清理封面缓存：删曲库无引用的缓存。专辑目录里的 cover.jpg 原图不碰；
	// 根目录 64 位 hex 是专辑封面的派生缩略图，属于可重建缓存，会被清掉。
	// force 也只保留 2 分钟「刚写入」保护，因此必须持有扫描槽位：否则扫描已落盘、
	// 尚未 replace 的新封面会被当成无引用文件删掉，曲库提交后便指向 404。
	mux.HandleFunc("/api/cover/gc", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "cover_gc_viewer_denied", "只读访客不能清理封面缓存", nil)
			return
		}
		if r.Method != http.MethodPost {
			WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
			return
		}
		if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
			WriteErrC(w, http.StatusConflict, "cover_gc_busy", "扫描、修复或整理任务进行中，请等任务结束后再清理封面缓存", nil)
			return
		}
		defer jobs.ScanJobBusy.Store(false)
		// 曲库损坏时底层 GC 会直接返回 0（宁可不清也不能删空缓存）。必须在接口层
		// 说清楚是「跳过」而不是「没有可清理的文件」，否则用户只会看到清 0 个。
		if store.DBCorrupt() {
			WriteErrC(w, http.StatusConflict, "cover_gc_db_corrupt", "曲库文件损坏，已跳过清理：请先修复曲库或恢复备份，否则无法判断哪些封面仍被引用", nil)
			return
		}
		freed, removed, failed, statFailed := scan.CoverStoreGC(true)
		msg := fmt.Sprintf("已清理 %d 个未引用的封面缓存，释放 %s", removed, humanBytes(freed))
		if failed > 0 {
			msg += fmt.Sprintf("；另有 %d 个删除失败（文件被占用或缓存目录不可写），详见日志", failed)
		}
		if statFailed > 0 {
			msg += fmt.Sprintf("；另有 %d 个文件或目录无法检查（权限或 IO 异常），详见日志", statFailed)
		}
		code := "cover_gc_done"
		if failed > 0 || statFailed > 0 {
			code = "cover_gc_done_warn"
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "removed": removed, "failed": failed,
			"stat_failed": statFailed, "bytes": freed, "message": msg,
			"message_code": code,
			"message_params": core.Obj{"removed": removed, "size": humanBytes(freed),
				"failed": failed, "stat_failed": statFailed}})
	}))

	// 轻量互斥状态：设置页在「任务进行中」时用它轮询何时恢复清理按钮，
	// 避免每 5 秒重新统计一次封面目录（大库上是实打实的磁盘 IO）。
	// 单独路径而不是复用 /api/cover/gc：后者在 postOnlyAPIs 清单里，只允许 POST。
	mux.HandleFunc("/api/cover/gc/status", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if GatewayViewer(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_cover_status_denied", "只读访客不能查看缓存维护状态", nil)
			return
		}
		if r.Method != http.MethodGet {
			WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
			return
		}
		// ?wait=1 长轮询：任务结束立即返回（最多挂 20 秒），
		// 前端不用按固定间隔反复问，按钮恢复也从「最多 5 秒」变成「最多 200ms」。
		if r.URL.Query().Get("wait") == "1" {
			deadline := time.Now().Add(coverGCStatusWait)
			for jobs.ScanJobBusy.Load() && time.Now().Before(deadline) {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(coverGCStatusPoll):
				}
			}
		}
		WriteJSON(w, 200, core.Obj{"job_busy": jobs.ScanJobBusy.Load()})
	}))

	mux.HandleFunc("/api/cache/clear", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
			return
		}
		files, size, failed := ClearPlayCache()
		msg := fmt.Sprintf("已清理 %d 个试听缓存文件，释放 %s", files, humanBytes(size))
		if len(failed) > 0 {
			msg += fmt.Sprintf("；%d 个文件删除失败", len(failed))
		}
		code := "play_cache_clear_done"
		if len(failed) > 0 {
			code = "play_cache_clear_done_warn"
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "files": files, "bytes": size, "failed": failed, "message": msg,
			"message_code":   code,
			"message_params": core.Obj{"files": files, "size": humanBytes(size), "failed": len(failed)}})
	}))

	mux.HandleFunc("/api/sources", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfg := store.LoadConfig()
		src := core.Obj{}
		for _, name := range []string{"lrclib", "netease", "qq"} {
			state := "unknown"
			msg, msgCode := "", ""
			if provider.ProviderOn(cfg, name) {
				if name == "lrclib" {
					if lr, ok := cfg["lrclib"].(core.Obj); ok && core.Str(lr["contact"]) == "" {
						state, msg = "warn", "LRCLIB 对匿名客户端限流较严，建议在「歌词选项」填联系邮箱；遇到 429 或提示受限时尤其需要"
						msgCode = "source_lrclib_contact_missing"
					} else {
						state = "ok"
					}
				} else {
					state = "ok"
				}
			} else {
				state, msg, msgCode = "warn", "已在设置里关闭", "source_disabled"
			}
			label := map[string]string{"lrclib": "LRCLIB", "netease": "网易云", "qq": "QQ音乐"}[name]
			src[name] = core.Obj{"state": state, "message": msg, "message_code": msgCode,
				"ts": time.Now().Unix(), "label": label}
		}
		out := core.Obj{"sources": src}
		if r.URL.Query().Get("probe") == "1" {
			// 同步接口里串行打多个平台，最坏要几分钟：飞牛网关/反代早超时了，
			// 用户拿到的是 504 错误页而不是 JSON。这里给整次探测一个总超时，
			// 用 WithCtx 把 ctx 挂到 provider 层，超时即中断在途请求。
			probeCtx, cancelProbe := context.WithTimeout(r.Context(), providerProbeTimeout)
			defer cancelProbe()
			pcfg, done := provider.WithCtx(cfg, probeCtx)
			defer done()
			sample := core.Obj{"netease": 0, "qq": 0, "qq_lyric": false, "timeout": false}
			probeTrack := core.Obj{"title": "海阔天空", "artist": "BEYOND", "duration": 0}
			if c := provider.SearchNetease(pcfg, probeTrack, 8); len(c) > 0 {
				sample["netease"] = len(c)
			}
			if probeCtx.Err() == nil {
				if c := provider.SearchQQ(pcfg, probeTrack, 8); len(c) > 0 {
					sample["qq"] = len(c)
					if lyric := provider.QqLyric(pcfg, c[0].ID); strings.TrimSpace(lyric) != "" {
						sample["qq_lyric"] = true
					}
				}
			}
			if probeCtx.Err() != nil {
				sample["timeout"] = true
				out["probe_note"] = fmt.Sprintf("探测超时（%d 秒），部分平台状态可能没取到，可稍后重试", int(providerProbeTimeout/time.Second))
			}
			out["sample"] = sample
		}
		WriteJSON(w, 200, out)
	}))

	mux.HandleFunc("/api/cookie/check", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
			return
		}
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		cfg := store.LoadConfig()
		netCookie := provider.ProviderCookie(cfg, "netease")
		qqCookie := provider.ProviderCookie(cfg, "qq")
		// 只有显式粘贴了新 Cookie 才覆盖；空串表示「沿用已保存的 Cookie」。
		// 保存后前端输入框出于安全不回显明文，若把空串当成覆盖值，重新打开
		// 设置页的自动检测就会误报「未填写」，让人以为 Cookie 没保存上。
		if v, ok := body["netease"]; ok {
			if s := strings.TrimSpace(core.Str(v)); s != "" {
				netCookie = s
			}
		}
		if v, ok := body["qq"]; ok {
			if s := strings.TrimSpace(core.Str(v)); s != "" {
				qqCookie = s
			}
		}
		netHealth := provider.NeteaseCookieHealth(cfg, netCookie)
		qqHealth := provider.QqCookieHealth(cfg, qqCookie)
		now := time.Now().Unix()
		WriteJSON(w, 200, core.Obj{
			"netease": core.Obj{"state": netHealth.State, "message": netHealth.Message, "ts": now,
				"message_code": netHealth.Code, "message_params": netHealth.Params},
			"qq": core.Obj{"state": qqHealth.State, "message": qqHealth.Message, "ts": now,
				"message_code": qqHealth.Code, "message_params": qqHealth.Params},
		})
	}))

	mux.HandleFunc("/api/netprobe", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		hosts := netProbeHosts
		var rows []interface{}
		okCount := 0
		for _, h := range hosts {
			start := time.Now()
			conn, err := net.DialTimeout("tcp", h, netProbeDialTimeout)
			ms := time.Since(start).Milliseconds()
			cell := core.Obj{"ok": err == nil, "ms": ms}
			if err != nil {
				cell["err"] = err.Error()
			} else {
				okCount++
				_ = conn.Close() // 探测连接已建立，关闭失败不影响连通性结论
			}
			rows = append(rows, core.Obj{"host": h, "ipv4": []interface{}{}, "tcp4": cell,
				"tls4": cell, "tcp6": nil, "http": cell})
		}
		verdict := "三个源都连不上，检查 NAS 的出网 / DNS / 代理设置"
		verdictCode := "netprobe_all_down"
		if okCount == len(hosts) {
			verdict = "三个源都能直连，歌词检索应该没问题"
			verdictCode = "netprobe_all_ok"
		} else if okCount > 0 {
			verdict = fmt.Sprintf("%d/%d 个源可连通，失败的源会在检索时被跳过", okCount, len(hosts))
			verdictCode = "netprobe_partial"
		}
		WriteJSON(w, 200, core.Obj{"rows": rows, "verdict": verdict, "verdict_code": verdictCode,
			"verdict_params": core.Obj{"ok": okCount, "total": len(hosts)}})
	}))

	mux.HandleFunc("/api/track/flag", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		id := core.Str(body["id"])
		rec := jobs.TrackByID(id)
		if rec == nil {
			WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
			return
		}
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		flag := core.Str(body["flag"])
		val, _ := body["value"].(bool)
		// 带读取基线落盘：标记只改 flags/manual 相关字段，后台任务在这期间
		// 写入的 lrc_path、标签、核对结论不能被整条记录覆盖。
		base := core.CopyObj(rec)
		ok, code, msg, params := fix.SetFlag(rec, flag, val, dryRun)
		if !ok {
			WriteErrC(w, 400, code, msg, params)
			return
		}
		// 历史脏数据：旧版本可能把清空的 issues 存成 JSON null，这里无论取消还是
		// 标记都归一成 []，既修复库里的脏数据，也保证返回前端的记录不会让
		// t.issues.length 抛「Cannot read properties of null」。
		scan.SetIssues(rec, scan.IssueList(rec))
		if !dryRun {
			if err := jobs.SaveTrackBatch([]core.Obj{rec}, []core.Obj{base}); err != nil {
				WriteErrC(w, 500, "mark_save_failed", "标记保存失败："+err.Error(), core.Obj{"detail": err.Error()})
				return
			}
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "message": msg, "message_code": code, "track": rec})
	}))

	mux.HandleFunc("/api/track/flag-batch", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		ids := core.ParseStringList(body["ids"])
		flag := core.Str(body["flag"])
		val, _ := body["value"].(bool)
		dryRun := false
		if b, ok := body["dry_run"].(bool); ok {
			dryRun = b
		}
		if len(ids) == 0 {
			WriteErrC(w, 400, "no_tracks_selected", "未选择曲目", nil)
			return
		}
		switch flag {
		case "instrumental", "perfect", "notbilingual", "clear":
		default:
			WriteErrC(w, 400, "unsupported_mark", "不支持的标记："+flag, core.Obj{"flag": flag})
			return
		}
		var tracks []interface{} = []interface{}{}
		var skipped []interface{} = []interface{}{}
		var updated []core.Obj
		var updatedBases []core.Obj
		for _, id := range ids {
			rec := jobs.TrackByID(id)
			if rec == nil {
				skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不存在（可能还没扫描）", "reason_code": "track_not_found"})
				continue
			}
			base := core.CopyObj(rec)
			if flag == "clear" {
				// 与 1.8.38 批量「取消标记」一致：三种人工标记一起撤销
				for _, n := range []string{"instrumental", "perfect", "notbilingual"} {
					fix.SetFlag(rec, n, false, true)
				}
				scan.SetIssues(rec, scan.IssueList(rec)) // 归一历史 null issues
				updated = append(updated, rec)
				updatedBases = append(updatedBases, base)
				tracks = append(tracks, rec)
				continue
			}
			if ok, code, msg, params := fix.SetFlag(rec, flag, val, dryRun); ok {
				scan.SetIssues(rec, scan.IssueList(rec)) // 同单曲入口：归一历史 null issues
				updated = append(updated, rec)
				updatedBases = append(updatedBases, base)
				tracks = append(tracks, rec)
			} else {
				skipped = append(skipped, core.Obj{"id": id, "name": core.Str(rec["name"]), "reason": msg, "reason_code": code,
					"reason_params": params})
			}
		}
		if len(updated) > 0 && !dryRun {
			// 一次落盘；带读取基线，避免覆盖并发任务刚写入的其它字段。
			if err := jobs.SaveTrackBatch(updated, updatedBases); err != nil {
				WriteErrC(w, 500, "mark_save_failed", "标记保存失败："+err.Error(), core.Obj{"detail": err.Error()})
				return
			}
			scan.LibraryCache.Reset()
		}
		label := map[string]string{"perfect": "标记已处理", "instrumental": "标记纯音乐",
			"notbilingual": "标记非双语", "clear": "取消标记"}[flag]
		msg := label + fmt.Sprintf(" %d 首", len(tracks))
		if len(skipped) > 0 {
			msg += fmt.Sprintf("，跳过 %d 首", len(skipped))
		}
		code := map[string]string{
			"perfect": "flag_batch_perfect", "instrumental": "flag_batch_instrumental",
			"notbilingual": "flag_batch_notbilingual", "clear": "flag_batch_clear",
		}[flag]
		WriteJSON(w, 200, core.Obj{"ok": true, "message": msg, "tracks": tracks, "skipped": skipped,
			"message_code":   code,
			"message_params": core.Obj{"n": len(tracks), "skipped": len(skipped)}})
	}))

	mux.HandleFunc("/api/album/versions", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// 串行搜索多平台并拉专辑详情，改为后台任务避免网关超时（504）。
		req := core.Obj{"album_id": q.Get("album_id"), "album_name": q.Get("album_name"),
			"artist": q.Get("artist"), "platforms": q.Get("platforms")}
		j := jobs.StartAlbumVersions(req, "查询专辑版本")
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/album/download/preview", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		// 逐首检索平台歌词生成差异，曲目多时很慢，改为后台任务避免网关超时（504）。
		j := jobs.StartAlbumPreview(body, "生成整张专辑预览")
		WriteJSON(w, 200, j.Snapshot())
	}))

	mux.HandleFunc("/api/album/name", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		albumID := core.Str(body["album_id"])
		if albumID == "" {
			WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
			return
		}
		source := core.OrDefault(core.Str(body["source"]), "手动")
		pid := core.Str(body["album_meta_id"])
		if pid == "" {
			pid = core.Str(body["id"])
		}
		var songs []interface{}
		if v, ok := body["songs"].([]interface{}); ok {
			songs = v
		}
		var songsMeta []interface{}
		if v, ok := body["songs_meta"].([]interface{}); ok {
			songsMeta = v
		}
		tracksTotal := core.NumOr(body["tracks_total"], 0)
		if pid != "" && len(songs) == 0 {
			if det := albummeta.AlbumDetailFor(store.LoadConfig(), source, pid); det != nil {
				songs = core.ToAnySlice(det.Songs)
				songsMeta = albummeta.SongsMetaAny(det.SongsMeta)
				if tracksTotal == 0 {
					tracksTotal = float64(albummeta.OrDefaultInt(det.Size, len(det.Songs)))
				}
			}
		}
		meta := core.Obj{"name": core.Str(body["name"]), "artist": core.Str(body["artist"]),
			"year": core.NumOr(body["year"], 0), "source": source, "id": pid,
			"tracks_total": tracksTotal, "songs": songs, "songs_meta": songsMeta,
			"score": core.NumOr(body["score"], 100), "title_rate": core.NumOr(body["title_rate"], 0),
			"version_diff": 0, "checked": time.Now().Unix(),
			"manual": true, "state": "auto"}
		if err := albummeta.SaveAlbumMeta(albumID, meta); err != nil {
			WriteErrC(w, 500, "album_meta_save_failed", "保存专辑信息失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		// 默认只记录匹配，不下载。下载必须由前端明确传 download=true，
		// 并且走差异预览确认，避免“选个版本就整张覆盖”。
		download := false
		if b, ok := body["download"].(bool); ok {
			download = b
		}
		var ids []string
		for _, t := range jobs.TrackList() {
			if core.Str(t["album_id"]) == albumID {
				ids = append(ids, core.Str(t["id"]))
			}
		}
		var job interface{}
		if download && len(ids) > 0 {
			j := jobs.StartDownload(core.Obj{"ids": ids, "dry_run": false}, "整张专辑补歌词")
			if j != nil {
				job = j.Snapshot()
			} else {
				// 已有下载任务在跑：专辑匹配仍然成功，只是本次补歌词没排上队。
				job = core.Obj{"error": "已有下载任务在进行，跳过本次补歌词"}
			}
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "songs": len(ids), "job": job})
	}))

	mux.HandleFunc("/api/album/unmatch", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		var ids []string
		if v, ok := body["ids"].([]interface{}); ok {
			for _, x := range v {
				if s := strings.TrimSpace(core.Str(x)); s != "" {
					ids = append(ids, s)
				}
			}
		}
		if id := strings.TrimSpace(core.Str(body["album_id"])); id != "" {
			found := false
			for _, x := range ids {
				if x == id {
					found = true
				}
			}
			if !found {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
			return
		}
		if err := albummeta.DeleteAlbumMeta(ids...); err != nil {
			WriteErrC(w, 500, "unmatch_failed", "取消匹配失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "count": len(ids)})
	}))

	mux.HandleFunc("/api/album/meta/edit", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
		body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
		if !ok {
			return
		}
		albumID := core.Str(body["album_id"])
		if albumID == "" {
			WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
			return
		}
		albumName := strings.TrimSpace(core.Str(body["album_name"]))
		albumArtist := strings.TrimSpace(core.Str(body["album_artist"]))
		if len(albumName) > 200 || len(albumArtist) > 200 {
			WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人过长", nil)
			return
		}
		var albumTracks []core.Obj
		for _, t := range jobs.TrackList() {
			if core.Str(t["album_id"]) == albumID {
				albumTracks = append(albumTracks, t)
			}
		}
		if len(albumTracks) == 0 {
			WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
			return
		}
		// 单曲级覆盖：只改用户明确提交的曲目，未提交的曲目保持原样。
		overrides := map[string]core.Obj{}
		if raw, ok := body["tracks"].([]interface{}); ok {
			for _, x := range raw {
				m, _ := x.(map[string]interface{})
				id := core.Str(m["id"])
				if id != "" {
					overrides[id] = core.Obj(m)
				}
			}
		}
		recs := make([]core.Obj, 0, len(albumTracks))
		bases := make([]core.Obj, 0, len(albumTracks))
		failed := []string{}
		failedItems := []core.Obj{}
		fail := func(t core.Obj, code, msg string, params core.Obj) {
			name := core.Str(t["name"])
			p := core.Obj{"name": name}
			for k, v := range params {
				p[k] = v
			}
			failed = append(failed, name+"："+msg)
			failedItems = append(failedItems, core.Obj{
				"error_code": code, "params": p, "error": name + "：" + msg,
			})
		}
		// 选中封面到写库完成之间钉住缓存文件，避免并发手动 GC 把旧缓存删掉后
		// 曲库落库指向不存在的文件。SaveTrackBatch 在函数末尾，defer 到最后才 unpin。
		coverPins := []func(){}
		defer func() {
			for _, unpin := range coverPins {
				unpin()
			}
		}()
		tagsChanged := false
		overrideAlbumChanged, overrideArtistChanged := false, false
		for _, t := range albumTracks {
			updates := map[string]string{}
			var cover []byte
			overrideAlbum, overrideArtist := false, false
			if albumName != "" && core.Str(t["album"]) != albumName {
				updates["album"] = albumName
			}
			if albumArtist != "" && core.Str(t["album_artist_tag"]) != albumArtist {
				updates["album_artist"] = albumArtist
			}
			if ov, ok := overrides[core.Str(t["id"])]; ok {
				if v := strings.TrimSpace(core.Str(ov["title"])); v != "" && v != core.Str(t["title"]) {
					updates["title"] = v
				}
				if v := strings.TrimSpace(core.Str(ov["artist"])); v != "" && v != core.Str(t["artist"]) {
					updates["artist"] = v
				}
				if v := strings.TrimSpace(core.Str(ov["album"])); v != "" && v != core.Str(t["album"]) {
					updates["album"] = v
					overrideAlbum = true
				}
				if v := strings.TrimSpace(core.Str(ov["album_artist"])); v != "" && v != core.Str(t["album_artist_tag"]) {
					updates["album_artist"] = v
					overrideArtist = true
				}
				if v := strings.TrimSpace(core.Str(ov["track_no"])); v != "" && v != core.Str(t["track_no"]) {
					updates["track"] = v
				}
				if raw := strings.TrimSpace(core.Str(ov["cover_data"])); raw != "" {
					if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
						raw = raw[i+1:]
					}
					b, err := base64.StdEncoding.DecodeString(raw)
					if err != nil {
						fail(t, "cover_invalid_base64", "封面数据不是有效的 base64", nil)
						continue
					}
					if len(b) == 0 || len(b) > media.CoverEmbedMax {
						fail(t, "cover_empty", "封面为空或超过大小上限", nil)
						continue
					}
					norm, _, err := media.NormalizeCoverForEmbedding(b)
					if err != nil {
						fail(t, "cover_unrecognized", "封面无法识别 "+err.Error(), core.Obj{"detail": err.Error(), "detail_code": "cover_decode_failed"})
						continue
					}
					cover = norm
				}
			}
			if len(updates) == 0 && len(cover) == 0 {
				continue
			}
			if b, _ := t["tag_writable"].(bool); !b {
				fail(t, "tags_unsupported_format", "该格式不支持写标签", nil)
				continue
			}
			path := core.Str(t["path"])
			if path == "" {
				fail(t, "path_empty", "路径为空", nil)
				continue
			}
			// 写标签由 media 层做 staging + 校验 + rename，不再额外留底。
			if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
				fail(t, "tag_write_failed", "写标签失败 "+err.Error(), tagDetail(err))
				continue
			}
			rec := core.CopyObj(t)
			if len(cover) > 0 {
				// 新封面写入前先清掉旧引用：缓存写失败或 pin 失败时 rec 不能
				// 还留着旧 cover_embedded_path / cover_hash / cover_embedded，
				// 否则页面继续指向旧图（旧缓存被 GC 后 404），CoverFromEmbedded
				// 还会从旧 base64 回退。只在 pin 成功后才写回新路径。
				delete(rec, "cover_embedded_path")
				delete(rec, "cover_hash")
				delete(rec, "cover_embedded")
				coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
				if coverPath != "" {
					if len(coverBytes) > 0 {
						if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
							// 缓存没写成功就不能把曲库指向不存在的文件，否则封面必然 404。
							fail(t, "cover_cache_write_failed", "封面缓存写入失败 "+werr.Error(), core.Obj{"detail": werr.Error(), "detail_code": "cover_cache_write_io"})
							coverPath = ""
						}
					}
					if coverPath != "" {
						if unpin := media.PinCoverPath(coverPath); unpin != nil {
							coverPins = append(coverPins, unpin)
							rec["cover_embedded_path"] = coverPath
							rec["cover_hash"] = scan.CoverHashOfPath(coverPath)
						} else {
							fail(t, "cover_cache_missing", "封面缓存文件已丢失，请重试", nil)
						}
					}
				}
			}
			if v, ok := updates["album"]; ok {
				tagsChanged = true
				rec["album"] = v
				rec["album_name"] = scan.AlbumDisplayName(v, core.Str(rec["dir_album"]))
				rec["album_display"] = rec["album_name"]
				rec["is_single"] = false
			}
			if v, ok := updates["album_artist"]; ok {
				tagsChanged = true
				rec["album_artist_tag"] = v
				rec["album_artist"] = scan.ArtistMainOf(v)
			}
			if v, ok := updates["title"]; ok {
				rec["title"] = v
			}
			if v, ok := updates["artist"]; ok {
				rec["artist"] = v
				rec["artist_main"] = scan.ArtistMainOf(v)
				rec["artist_feat"] = core.ToAnySlice(scan.ArtistFeatOf(v))
			}
			if v, ok := updates["track"]; ok {
				rec["track_no"] = v
			}
			// 只在实际写成功后才记入 override 标志，预检/failed 不动元数据。
			overrideAlbumChanged = overrideAlbumChanged || overrideAlbum
			overrideArtistChanged = overrideArtistChanged || overrideArtist
			recs = append(recs, rec)
			bases = append(bases, t)
		}
		// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
		// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致，避免
		// 混名卡 / 按演唱者裂卡。必须放在所有字段更新完之后：只用旧
		// artist_main 算会把新专辑艺人的正确 id 算错。
		// 只改标题/封面时不算：曲库可能因别名配置变化等原因与当前投票口径
		// 存在差异，这时重算只改到 recs、组内其余曲目留在旧 id，反而裂卡。
		if tagsChanged {
			recomputeAlbumIDsForRecs(jobs.TrackList(), recs)
		}
		if err := jobs.SaveTrackBatch(recs, bases); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		// 保存人工值并记录锁定：后续自动刮削看到 tag_locked 会跳过这张专辑。
		// 只改单曲标题/演唱者时不动专辑元数据，避免凭空生成一条 review 状态。
		metaChanged := albumName != "" || albumArtist != ""
		metas := albummeta.LoadAlbumMeta()
		var meta core.Obj
		if m, ok := metas[albumID].(core.Obj); ok && m != nil {
			meta = core.CopyObj(m)
		} else {
			meta = core.Obj{}
		}
		oldMeta := core.CopyObj(meta) // 拆分后旧卡保留的展示字段从这里取
		if albumName != "" {
			meta["name"] = albumName
			meta["manual"] = true
			meta["state"] = "auto"
		}
		if albumArtist != "" {
			meta["artist"] = albumArtist
			meta["manual"] = true
			meta["state"] = "auto"
		}
		if locked, ok := body["tag_locked"].(bool); ok {
			if locked {
				meta["tag_locked"] = true
				metaChanged = true
			} else {
				if _, had := meta["tag_locked"]; had {
					delete(meta, "tag_locked")
					metaChanged = true
				}
			}
		}
		// album_id 重算后元数据要跟着迁到新 id：主迁移目标（曲目最多的新 id）
		// 保存本次提交的完整元数据；其余新 id 至少补上专辑名（不写 manual/
		// state，保留被自动匹配处理的可能）；旧 id 若已无曲目归属则删除，
		// 避免幽灵卡按旧名显示。
		targetMetaID := albumID
		{
			counts := map[string]int{}
			for _, rec := range recs {
				counts[core.Str(rec["album_id"])]++
			}
			// 与 migrateAlbumMetaAfterReid 同口径：数量相同时按 id 字典序，
			// 避免单曲 override 裂成两等份时主 meta 落到哪张不确定。
			best, bestN := albumID, -1
			for id, n := range counts {
				if n > bestN || (n == bestN && id < best) {
					best, bestN = id, n
				}
			}
			targetMetaID = best
		}
		// 单曲 override 改了专辑名 / 专辑艺人，但 body 级参数为空时，metaChanged
		// 此前为 false：不写 meta + 旧 id 清零被删 → 新卡丢封面 / 平台 id / 锁定。
		// 另外 album_id 变了（recompute 产生新组）也必须跟着迁元数据。
		if targetMetaID != albumID {
			metaChanged = true
		}
		metaChanged = metaChanged || overrideAlbumChanged || overrideArtistChanged
		if albumName == "" && overrideAlbumChanged {
			for _, rec := range recs {
				if core.Str(rec["album_id"]) == targetMetaID {
					if v := core.Str(rec["album_name"]); v != "" {
						meta["name"] = v
					}
					break
				}
			}
		}
		if albumArtist == "" && overrideArtistChanged {
			for _, rec := range recs {
				if core.Str(rec["album_id"]) == targetMetaID {
					if v := core.Str(rec["album_artist"]); v != "" {
						meta["artist"] = v
					}
					break
				}
			}
		}
		if metaChanged {
			if len(meta) > 0 {
				if err := albummeta.SaveAlbumMeta(targetMetaID, meta); err != nil {
					WriteErrC(w, 500, "tags_saved_album_meta_failed", "标签已写入，但专辑元数据保存失败："+err.Error(), core.Obj{"detail": err.Error()})
					return
				}
			}
			// 单曲级 override 造成多个新 id 时，主目标之外的组也要有元数据，
			// 否则裂出来的卡全是裸 id。
			seen := map[string]bool{targetMetaID: true, albumID: true}
			for _, rec := range recs {
				aid := core.Str(rec["album_id"])
				if aid == "" || seen[aid] {
					continue
				}
				seen[aid] = true
				extra := core.Obj{}
				if v := core.Str(rec["album_name"]); v != "" {
					extra["name"] = v
				}
				if len(extra) > 0 {
					_ = albummeta.SaveAlbumMeta(aid, extra)
				}
			}
			if targetMetaID != albumID {
				remaining := 0
				for _, t := range jobs.TrackList() {
					if core.Str(t["album_id"]) == albumID {
						remaining++
					}
				}
				if remaining == 0 {
					_ = albummeta.DeleteAlbumMeta(albumID)
				} else if albumMetaHasPlatform(oldMeta) {
					// 主目标已迁到新 id，但旧 id 还剩曲目：平台映射不能两边
					// 都挂（版本对比会按旧专辑拉列表），旧卡只留展示字段。
					if stripped := albumMetaWithoutPlatform(oldMeta); len(stripped) > 0 {
						if err := albummeta.SaveAlbumMeta(albumID, stripped); err != nil {
							Logf("warn", "Failed to clean up the old album platform mapping "+albumID+"："+err.Error())
						}
					}
				}
			}
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "changed": len(recs), "failed": failed, "error_items": failedItems})
	}))

	// 目录视图专属：按勾选曲目批量写 album / album_artist 标签，可选统一替换内嵌封面。
	// 与 album/meta/edit 的区别是按 album_dir 取曲目，不走 album_id 归并，
	// 因此同名多版本/被并到一张卡的专辑也能按各自文件夹分别写。
	// ids 是右侧勾选集合：给了就只写这些曲目，且每首仍必须落在 dir（含子目录）内，
	// 防止伪造 id 越过目录边界写别的文件夹；不给 ids 才兼容旧调用按整目录写。
	// 批量改标签时是否「要动封面」：实写必须拿到真实字节；预检允许只传意图位。
	// 抽成包级函数便于单测（预检传 12MB base64 只为拿回“将会写入”不值当）。
	mux.HandleFunc("/api/tracks/tags/edit", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
		body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
		if !ok {
			return
		}
		dir := strings.TrimSpace(core.Str(body["dir"]))
		albumName := strings.TrimSpace(core.Str(body["album_name"]))
		albumArtist := strings.TrimSpace(core.Str(body["album_artist"]))
		artist := strings.TrimSpace(core.Str(body["artist"])) // 曲目演唱者（artist），与专辑艺人分开
		if dir == "" {
			WriteErrC(w, 400, "missing_dir_path", "缺少目录路径", nil)
			return
		}
		// 可选统一封面：data URL 或裸 base64，解码后归一化；空串视为不改动封面。
		var cover []byte
		if raw := strings.TrimSpace(core.Str(body["cover_data"])); raw != "" {
			if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
				raw = raw[i+1:]
			}
			b, err := base64.StdEncoding.DecodeString(raw)
			if err != nil {
				WriteErrC(w, 400, "cover_invalid_base64", "封面数据不是有效的 base64", nil)
				return
			}
			if len(b) == 0 || len(b) > media.CoverEmbedMax {
				WriteErrC(w, 400, "cover_empty", "封面为空或超过大小上限", nil)
				return
			}
			norm, _, err := media.NormalizeCoverForEmbedding(b)
			if err != nil {
				err = core.NewDetailError("cover_decode_failed", err, core.Obj{"detail": err.Error()})
				WriteErrC(w, 400, "cover_unrecognized", "封面无法识别 "+err.Error(), causeDetail(err))
				return
			}
			cover = norm
		}
		var idSet map[string]bool
		if raw, has := body["ids"]; has {
			ids := core.ParseStringList(raw)
			if len(ids) == 0 {
				WriteErrC(w, 400, "no_tracks_selected", "未选择曲目", nil)
				return
			}
			idSet = make(map[string]bool, len(ids))
			for _, id := range ids {
				idSet[id] = true
			}
		}
		dryRun := core.Truthy(body["dry_run"])
		// 预检只需要「会改封面」这个事实：前端不带 12MB 图的 base64（省请求体和解码），
		// 用 has_cover 表达意图；实写时仍然必须有真实字节，绝不允许只凭意图写空封面。
		coverIntent := tagEditCoverIntent(body, cover, dryRun)
		if albumName == "" && albumArtist == "" && artist == "" && !coverIntent {
			WriteErrC(w, 400, "album_meta_empty", "专辑名、专辑艺人、演唱者、封面至少提供一个", nil)
			return
		}
		if len(albumName) > 200 || len(albumArtist) > 200 || len(artist) > 200 {
			WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人/演唱者过长", nil)
			return
		}
		dirNorm := filepath.Clean(dir)
		// 只认曲库里真实存在的目录，杜绝传任意路径写盘；传了 ids 时再按勾选集合过滤。
		targets := selectTagEditTargets(jobs.TrackList(), dirNorm, idSet)
		if len(targets) == 0 {
			if idSet != nil {
				WriteErrC(w, 404, "directory_tracks_not_found", "所选曲目不在该目录下（或目录不在曲库中）", nil)
			} else {
				WriteErrC(w, 404, "directory_empty", "该目录下没有曲目（或目录不在曲库中）", nil)
			}
			return
		}
		recs := make([]core.Obj, 0, len(targets))
		bases := make([]core.Obj, 0, len(targets))
		failed := []string{}
		failedItems := []core.Obj{}
		fail := func(t core.Obj, code, msg string, params core.Obj) {
			name := core.Str(t["name"])
			p := core.Obj{"name": name}
			for k, v := range params {
				p[k] = v
			}
			failed = append(failed, name+"："+msg)
			failedItems = append(failedItems, core.Obj{
				"error_code": code, "params": p, "error": name + "：" + msg,
			})
		}
		// 选中封面到写库完成之间钉住缓存文件（同上，SaveTrackBatch 在函数末尾）。
		coverPins := []func(){}
		defer func() {
			for _, unpin := range coverPins {
				unpin()
			}
		}()
		changed := 0
		tagsChanged := false
		artistChanged := false
		for _, t := range targets {
			updates := map[string]string{}
			if albumName != "" && core.Str(t["album"]) != albumName {
				updates["album"] = albumName
			}
			if albumArtist != "" && core.Str(t["album_artist_tag"]) != albumArtist {
				updates["album_artist"] = albumArtist
			}
			if artist != "" && core.Str(t["artist"]) != artist {
				updates["artist"] = artist
			}
			// 没有文本改动也没有封面时跳过；只有封面时仍逐首写内嵌封面。
			// 预检时 coverIntent 里可能只有 has_cover 意图（没有真实字节），也要如实计入。
			if len(updates) == 0 && !coverIntent {
				continue
			}
			// 不可写/无路径的曲目在 dry-run 也要计入 failed：预检的职责就是
			// 真实预告「哪些会失败」，否则预检通过、实写却跳过，承诺对不上。
			if b, _ := t["tag_writable"].(bool); !b {
				fail(t, "tags_unsupported_format", "该格式不支持写标签", nil)
				continue
			}
			path := core.Str(t["path"])
			if path == "" {
				fail(t, "path_empty", "路径为空", nil)
				continue
			}
			if dryRun {
				changed++
				continue
			}
			if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
				fail(t, "tag_write_failed", "写标签失败 "+err.Error(), tagDetail(err))
				continue
			}
			rec := core.CopyObj(t)
			if len(cover) > 0 {
				// 新封面写入前先清掉旧引用：缓存写失败或 pin 失败时 rec 不能
				// 还留着旧 cover_embedded_path / cover_hash / cover_embedded，
				// 否则页面继续指向旧图（旧缓存被 GC 后 404），CoverFromEmbedded
				// 还会从旧 base64 回退。只在 pin 成功后才写回新路径。
				delete(rec, "cover_embedded_path")
				delete(rec, "cover_hash")
				delete(rec, "cover_embedded")
				// 与专辑级编辑一致：回填封面缓存路径并落盘 sidecar，封面立即在界面生效。
				// 写入失败时不回填，避免曲库指向不存在文件导致封面 404。
				coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
				if coverPath != "" {
					if len(coverBytes) > 0 {
						if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
							fail(t, "cover_cache_write_failed", "封面缓存写入失败 "+werr.Error(), core.Obj{"detail": werr.Error(), "detail_code": "cover_cache_write_io"})
							coverPath = ""
						}
					}
					if coverPath != "" {
						if unpin := media.PinCoverPath(coverPath); unpin != nil {
							coverPins = append(coverPins, unpin)
							rec["cover_embedded_path"] = coverPath
							rec["cover_hash"] = scan.CoverHashOfPath(coverPath)
						} else {
							fail(t, "cover_cache_missing", "封面缓存文件已丢失，请重试", nil)
						}
					}
				}
			}
			if v, ok := updates["album"]; ok {
				tagsChanged = true
				rec["album"] = v
				rec["album_name"] = scan.AlbumDisplayName(v, core.Str(rec["dir_album"]))
				rec["album_display"] = rec["album_name"]
				rec["is_single"] = false
			}
			if v, ok := updates["album_artist"]; ok {
				tagsChanged = true
				artistChanged = true
				rec["album_artist_tag"] = v
				rec["album_artist"] = scan.ArtistMainOf(v)
			}
			if v, ok := updates["artist"]; ok {
				applyTrackArtistFields(rec, v)
			}
			recs = append(recs, rec)
			bases = append(bases, t)
			changed++
		}
		// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
		// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致；逐首拿
		// artist_main 计算会让合辑 / feat 专辑按演唱者裂成 N 张单曲卡。
		// 只改封面时不算：曲库可能因别名配置变化等原因与当前投票口径存在
		// 差异，这时重算只改到勾选曲目、同组其余曲目留在旧 id，反而裂卡。
		var reid map[string]map[string]bool
		if tagsChanged {
			reid = recomputeAlbumIDsForRecs(jobs.TrackList(), recs)
		}
		if !dryRun && len(recs) > 0 {
			if err := jobs.SaveTrackBatch(recs, bases); err != nil {
				WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
				return
			}
			// 匹配元数据跟着 album_id 迁移：新卡保留旧卡的平台映射/锁定状态，
			// 旧 id 若已无曲目归属则一并清理，避免幽灵专辑。
			migrateAlbumMetaAfterReid(reid, core.Str(body["album_name"]), artistChanged, recs)
		}
		WriteJSON(w, 200, core.Obj{"ok": true, "dir": dir, "count": len(targets), "changed": changed, "failed": failed, "error_items": failedItems, "dry_run": dryRun})
	}))

	mux.HandleFunc("/api/album/tag/preview", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		albumID := r.URL.Query().Get("album_id")
		if albumID == "" {
			WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
			return
		}
		var tracks []core.Obj
		for _, t := range jobs.TrackList() {
			if core.Str(t["album_id"]) == albumID {
				tracks = append(tracks, t)
			}
		}
		if len(tracks) == 0 {
			WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
			return
		}
		metas := albummeta.LoadAlbumMeta()
		meta := core.Obj{}
		if m, ok := metas[albumID].(core.Obj); ok && m != nil {
			meta = core.CopyObj(m)
		}
		name := core.Str(meta["name"])
		if name == "" {
			name = core.Str(tracks[0]["album_name"])
		}
		artist := core.Str(meta["artist"])
		if artist == "" {
			artist = core.Str(tracks[0]["album_artist"])
		}
		slots, kind := albummeta.TrackSlotMap(tracks, meta)
		views := make([]interface{}, 0, len(tracks))
		for _, t := range tracks {
			item := core.Obj{
				"id":       core.Str(t["id"]),
				"name":     core.Str(t["name"]),
				"title":    core.Str(t["title"]),
				"artist":   core.Str(t["artist"]),
				"track_no": core.Str(t["track_no"]),
			}
			if s, ok := slots[core.Str(t["id"])]; ok {
				item["suggest_no"] = core.NumOr(s["no"], 0)
				item["suggest_title"] = core.Str(s["title"])
				item["match"] = core.Str(s["how"])
			}
			views = append(views, item)
		}
		WriteJSON(w, 200, core.Obj{
			"ok": true, "album_id": albumID, "matched": kind != "no_songs", "kind": kind,
			"album": core.Obj{"name": name, "artist": artist,
				"year": core.NumOr(meta["year"], 0), "source": core.Str(meta["source"]),
				"id": core.Str(meta["id"])},
			"tracks": views,
		})
	}))

	mux.HandleFunc("/api/albums/resolve", RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		ids := core.ParseStringList(body["album_ids"])
		if len(ids) == 0 {
			// 空 ids 以前会解析全库；误调用会把整库发到平台并写专辑元数据。
			WriteErrC(w, 400, "album_ids_empty", "album_ids 不能为空", nil)
			return
		}
		// 匹配是长耗时网络任务，改为后台队列执行，HTTP 立即返回任务快照，
		// 避免飞牛网关/反代等待超时返回 504（前端表现为「响应解析失败」）。
		if cur := jobs.Default.ActiveByKind("resolve"); cur != nil {
			WriteJSON(w, 200, cur.Snapshot())
			return
		}
		j := jobs.StartResolve(body, "自动匹配专辑")
		WriteJSON(w, 200, j.Snapshot())
	}))

	// 静态资源
	sub, _ := fs.Sub(assets, "web")
	fileServer := http.FileServer(http.FS(sub))
	// 静态文件内容在进程内不变，ETag 只算一次；键是 embed.FS 内的相对路径。
	var staticTags sync.Map
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// 网关普通用户也可以打开页面，但只读访客的写操作在 RequireAuth 里拦截。
		// 页面/脚本/样式每次启动都重新校验：手机浏览器常把旧版 UI 缓存住，
		// 表现就是「手机端跟不上 Web 端」。embed.FS 没有修改时间，只能显式声明。
		if cacheableStatic(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		// 除登录页外，所有 HTML 页面都要求已登录；将来新增页面默认受保护。
		// JS / CSS / 图标保持公开，登录页本身需要它们才能渲染。
		if (filepath.Ext(r.URL.Path) == ".html" && r.URL.Path != "/login.html") ||
			r.URL.Path == "/" {
			// 内置默认账号的初始密码还没改过：即使飞牛网关已认证，也先回
			// 登录页完成一次改密，改完才能进主界面。
			if store.MustChangePassword(store.LoadConfig()) {
				http.Redirect(w, r, "/login.html", http.StatusFound)
				return
			}
			// 首次使用必须先走登录/首次设置页。飞牛网关会注入 X-Trim-Userid，
			// IsAuthed 会直接为 true；若只判断登录态，首次打开会绕过设置页
			// 直接进主界面，再自动弹出设置抽屉。这里以「是否已设置管理员
			// 凭据」为准，未设置时即使网关已认证也先跳 login.html。
			if !TokenEnabled() || !IsAuthed(r) {
				http.Redirect(w, r, "/login.html", http.StatusFound)
				return
			}
		}
		if r.URL.Path == "/ui-icon.png" {
			if b, err := fs.ReadFile(assets, "ui/ui-icon.png"); err == nil {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(b)
				return
			}
		}
		// 主页面注入静态资源版本号：浏览器/网关（飞牛反代）常把入口脚本与
		// style.css 缓存住，升级后仍是旧 UI（表现为「装了新版、行为没变」）。
		// 带上版本号后 URL 随版本变化，必然重新拉取；embed.FS 无修改时间，
		// 只能靠 URL 破缓存。版本号不变、但内容变了的补丁版本（如 2.3.14 内
		// 迭代），再用入口 native/app.mjs 的短哈希作后缀兜底。
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			if b, err := fs.ReadFile(assets, "web/index.html"); err == nil {
				cacheKey := VERSION
				if js, err := fs.ReadFile(assets, "web/native/app.mjs"); err == nil {
					sum := sha256.Sum256(js)
					cacheKey = VERSION + "-" + hex.EncodeToString(sum[:4])
				}
				// 唯一形态是原生 ES module（入口 native/app.mjs）；拼接形态已退场。
				page := strings.ReplaceAll(string(b), `src="native/app.mjs"`, `src="native/app.mjs?v=`+cacheKey+`"`)
				page = strings.ReplaceAll(page, `href="style.css"`, `href="style.css?v=`+cacheKey+`"`)
				// 页面正文里已经带了版本号与脚本哈希，标签按改写后的正文算。
				pageTag := weakETag(VERSION, "index.html", page)
				w.Header().Set("ETag", pageTag)
				if ifNoneMatch(r.Header.Get("If-None-Match"), pageTag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(w, page)
				return
			}
		}
		// 拼接形态（web/app.js + /classic.html）已退场，老书签/老链接直接回 410，
		// 免得用户看到裸 404 还以为前端坏了。只回一句指向唯一入口，不再说明历史。
		if r.URL.Path == "/classic.html" || r.URL.Path == "/app.js" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusGone)
			_, _ = io.WriteString(w, "该入口已下线，请打开站点首页（原生 ES module 入口）。\n")
			return
		}
		// 原生 ES module 入口把前端拆成上百个分段，静态资源又是 no-cache：
		// embed.FS 没有修改时间、FileServer 也不产生 ETag，每次打开页面都会把
		// 这些文件整包重传一遍。内容没变就回 304，只留响应头。
		if cacheableStatic(r.URL.Path) {
			if rel, ok := staticRelPath(r.URL.Path); ok {
				if tag, ok := staticETag(sub, rel, &staticTags); ok {
					w.Header().Set("ETag", tag)
					if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
						w.WriteHeader(http.StatusNotModified)
						return
					}
				}
			}
		}
		fileServer.ServeHTTP(w, r)
	})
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
