package httpapi

// HTTP 服务：静态页面 + JSON API。前端为 webapp（React + Vite）构建产物，
// 构建后嵌入二进制并从同一服务提供，接口契约与前端保持一致。

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const VERSION = core.Version

// albumDirInside 判断曲目专辑目录 ad 是否落在选中目录 dir 内（含自身与子目录）。
// 保持字面路径语义，按组件边界和目录身份判断，避免 /music/a 把 /music/ab 算进去。
func albumDirInside(ad, dir string) bool {
	switch store.RelateLexical(ad, dir) {
	case store.PathInside, store.PathSame:
		return true
	}
	return false
}

// selectTagEditTargets 从曲库全集中挑出本次要写标签的曲目：
// 若 idSet 非空，只保留 id 命中的曲目（右侧勾选集合）；无论是否指定 id，
// 每首仍必须落在 dir（含子目录）内，防止伪造/残留 id 越过目录边界写别的文件夹。
// tagEditCoverIntent 判断这次批量改标签是否需要动封面。
// 实写时必须真的有封面字节（cover），绝不凭 has_cover 意图写空封面；
// 预检（dry_run）允许只传 has_cover，省掉 12MB 图的 base64 往返。
func tagEditCoverIntent(body RequestBody, cover []byte, dryRun bool) bool {
	return len(cover) > 0 || (dryRun && core.Truthy(body["has_cover"]))
}

func tagEditTargetSelected(t model.Track, dirNorm string, idSet map[string]bool) bool {
	if idSet != nil && !idSet[t.ID] {
		return false
	}
	// 与前端 buildDirTree/tracksInDir 同一套兜底：album_dir 为空的老曲目
	// 用 path 父目录归属目录，否则树里可见、列表和批量写永远选不中。
	ad := t.AlbumDir
	if ad == "" && t.Path != "" {
		ad = filepath.Dir(t.Path)
	}
	if ad == "" {
		return false
	}
	return albumDirInside(filepath.Clean(ad), dirNorm)
}

func selectTagEditTargets(all []model.Track, dirNorm string, idSet map[string]bool) []model.Track {
	var targets []model.Track
	for _, t := range all {
		if tagEditTargetSelected(t, dirNorm, idSet) {
			targets = append(targets, t)
		}
	}
	return targets
}

// trackAlbumDirClean 与 scan.AlbumDirOf 同口径：优先 album_dir，空时退回 path 父目录。
func trackAlbumDirClean(t model.Track) string {
	ad := t.AlbumDir
	if ad == "" && t.Path != "" {
		ad = filepath.Dir(t.Path)
	}
	if ad == "" {
		return ""
	}
	return filepath.Clean(ad)
}

// collectTracksForRecompute 只收集本次重算涉及的目录下的曲目并转成视图副本。
// 以前每次改专辑名/标签都 ListTracks + TracksToObj 复制整库，十万首时单次保存
// 要分配整库对象；recomputeAlbumIDsForRecs 本身只按受影响目录分组，这里提前
// 用不克隆的 Each 过滤，分配量只跟当前专辑大小相关。
func collectTracksForRecompute(repo library.TrackRepository, recs []model.Track) []model.Track {
	dirs := map[string]bool{}
	for _, rec := range recs {
		if ad := scan.AlbumDirOf(rec); ad != "" {
			dirs[ad] = true
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	out := make([]model.Track, 0)
	repo.Each(func(t model.Track) {
		if dirs[trackAlbumDirClean(t)] {
			out = append(out, t.Clone())
		}
	})
	return out
}

// albumMetaHasPlatform 判断元数据是否带平台映射。同一 platform id / 封面 /
// manual 状态同时挂到两张卡上会让「版本对比」按旧专辑拉列表、封面错乱，
// 拆分时必须只保留在一边。
func albumMetaHasPlatform(meta model.AlbumMetaFields) bool {
	return core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "" || core.Str(meta["cover"]) != ""
}

// albumMetaWithoutPlatform 只保留卡片展示与用户标签锁字段，去掉平台映射，
// 让拆出去的组走自动匹配（暂时没有封面，匹配成功后恢复）。
func albumMetaWithoutPlatform(meta model.AlbumMetaFields) model.AlbumMetaFields {
	out := model.AlbumMetaFields{}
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
func migrateAlbumMetaAfterReidWithRepo(repo library.TrackRepository, reid map[string]map[string]bool, albumName string, artistChanged bool, recs []model.Track) {
	if len(reid) == 0 {
		return
	}
	metas := albummeta.LoadAlbumMeta()
	remaining := map[string]int{}
	repo.Each(func(t model.Track) {
		remaining[t.AlbumID]++
	})
	display, displayArtist := map[string]string{}, map[string]string{}
	for _, rec := range recs {
		name := core.Str(rec.Extra["album_name"])
		if name == "" {
			name = rec.Album
		}
		if name != "" {
			display[rec.AlbumID] = name
		}
		if rec.AlbumArtist != "" {
			displayArtist[rec.AlbumID] = rec.AlbumArtist
		}
	}
	for oldID, newIDs := range reid {
		oldMeta := model.AlbumMetaFields{}
		if m, ok := metas[oldID].(map[string]any); ok && m != nil {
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
					Logf("WARN", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
				}
			}
		}
		for nid := range newIDs {
			var meta model.AlbumMetaFields
			if nid == mainNewID && mappingOnNew {
				meta = core.CopyObj(oldMeta)
			} else {
				meta = model.AlbumMetaFields{}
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
				Logf("WARN", "Failed to migrate album metadata to the new album_id "+nid+"："+err.Error())
				continue
			}
		}
		if oldID != mainNewID && remaining[oldID] == 0 {
			if err := albummeta.DeleteAlbumMeta(oldID); err != nil {
				Logf("WARN", "删除旧专辑元数据失败 "+oldID+"："+err.Error())
			}
		}
	}
}

// Logf 由 bootstrap 注入，httpapi 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// applyTrackArtistFields 把曲目演唱者写进索引记录，并同步由它派生的
// artist_main / artist_feat。专辑分组键是 album_artist，不是曲目演唱者，
// 因此这里刻意不动 album_id / artist_id：只写勾选曲目时重算整组会把同组
// 其余曲目留在旧 id 而当场裂卡（与专辑页编辑 artist 的处理一致）。
func applyTrackArtistFields(rec map[string]any, artist string) {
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
func recomputeAlbumIDsForRecs(all, recs []model.Track) map[string]map[string]bool {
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
	view := map[string]model.Track{}
	for _, t := range all {
		if dirs[scan.AlbumDirOf(t)] && t.ID != "" {
			view[t.ID] = t.Clone()
		}
	}
	for _, rec := range recs {
		if rec.ID != "" {
			view[rec.ID] = rec.Clone()
		}
	}
	flat := make([]model.Track, 0, len(view))
	for _, t := range view {
		flat = append(flat, t)
	}
	// 与扫描一致：分组前先把「未分类专辑（目录名）」归并到目录真实专辑名，
	// 否则兜底名曲目会单独成组，投票成员比扫描少，算出的 id 与下次扫描不同。
	scan.NormalizeFallbackAlbumNames(flat)
	for _, t := range flat {
		if t.ID != "" {
			view[t.ID] = t
		}
	}
	type groupKey struct{ dir, name string }
	groups := map[groupKey][]model.Track{}
	for _, t := range flat {
		k := groupKey{scan.AlbumDirOf(t), core.Str(t.Extra["album_name"])}
		groups[k] = append(groups[k], t)
	}
	// 同一组的投票结果只算一次（整组 50 首就投票 50 次纯属浪费）。
	infos := map[groupKey]scan.AlbumGroupInfo{}
	reid := map[string]map[string]bool{}
	for i := range recs {
		rec := &recs[i]
		vt, ok := view[rec.ID]
		if !ok {
			continue
		}
		k := groupKey{scan.AlbumDirOf(vt), core.Str(vt.Extra["album_name"])}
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
		old := rec.AlbumID
		rec.AlbumID = info.AlbumID
		// artist_id 与 album_id 同源：按歌手范围批量下载 / 修复 / 重试读的是
		// 曲目 artist_id，只改 album_id 会让这些歌当场漏掉，等下次扫描才自愈。
		rec.ArtistID = info.ArtistID
		rec.AlbumArtist = info.AlbumArtist
		rec.SetExtra("album_artist_kind", info.Kind)
		rec.SetExtra("album_artist_share", info.Share)
		rec.SetExtra("is_single", info.Single)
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

// HTTP 层里的等待窗口：缓存维护长轮询、平台连通性探测、网络探测拨号，
// 以及按文件名兜底找路径的索引缓存。
const (
	coverGCStatusWait    = 20 * time.Second
	coverGCStatusPoll    = 200 * time.Millisecond
	providerProbeTimeout = 45 * time.Second
	netProbeDialTimeout  = 4 * time.Second
)

// Handler 组装整个 HTTP 面：一个 Server 实例 + 按域注册的路由 + 鉴权外壳。
// 测试可以自己 NewServer() 再换 App 里的实现，不必依赖包级全局。
func Handler(assets fs.FS) http.Handler {
	return NewServer().Routes(assets)
}

// HandlerWithManager 组装使用指定任务管理器的 HTTP 面，供生产入口与
// 后台监听/入库共用同一个 Manager。
func HandlerWithManager(assets fs.FS, m *jobs.Manager) http.Handler {
	return NewServerWithManager(m).Routes(assets)
}

// Routes 按域分组注册路由，具体 handler 见各 server_*.go。
func (s *Server) Routes(assets fs.FS) http.Handler {
	mux := http.NewServeMux()
	s.registerAuthRoutes(mux)
	s.registerSystemRoutes(mux)
	s.registerLibraryRoutes(mux)
	s.registerIntakeRoutes(mux)
	s.registerRegionRoutes(mux)
	s.registerOrganizeRoutes(mux)
	s.registerCueRoutes(mux)
	s.registerJobRoutes(mux)
	s.registerLosslessRoutes(mux)
	s.registerFixRoutes(mux)
	s.registerLyricRoutes(mux)
	s.registerMediaRoutes(mux)
	s.registerDiagRoutes(mux)
	s.registerAlbumRoutes(mux)
	s.registerAlbumEditRoutes(mux)
	maybeRegisterProfileRoutes(mux)

	// 静态资源与首页：具体逻辑在 server_static.go，这里只传依赖。
	// 静态根是 web：前端页面与打包资产都在 dist/ 下。
	// 新版主界面的成品页与 /assets/* 由 server_static.go 单独从 web/dist 取。
	sub, _ := fs.Sub(assets, "web")
	mux.HandleFunc("/", newStaticRoot(assets, sub))
	return GuardedHandler(mux)
}

type scanDiagsResponse struct {
	Items []jobs.ScanDiagBrief `json:"items"`
}

// requireGetOnly 是只读接口的统一方法守卫：GET/HEAD 放行，其它方法 405。
func requireGetOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
	return false
}

// scanDiagList 列出最近保留的扫描诊断快照，供设置页选择可下载的任务。
// 只返回 id、标题、时间与各分组数量，不返回完整路径；下载仍走 /api/scan/skipped。
func (s *Server) scanDiagList(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_scan_diag_denied", "只读访客不能查看扫描诊断清单", nil)
	}
	return httpkit.Response{Body: scanDiagsResponse{Items: jobs.RecentScanDiags(20)}}, nil
}

// handleScanSkipped 下载最近一次扫描的完整诊断清单。任务 summary 里的
// skipped_dirs 被截断到 200 条（避免 /api/jobs 轮询 JSON 过大），这里给全量。
// 内容包含完整的文件系统路径，因此和目录体检失败清单一样拒绝只读访客。
func (s *Server) handleScanSkipped(w http.ResponseWriter, r *http.Request) {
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
