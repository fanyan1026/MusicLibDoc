// Package httpapi 提供 HTTP 路由、鉴权与请求响应适配层。
package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// 官方要求：拿到授权路径和应用账号 ACL 后，仍要按「当前使用用户」的权限决定
// 是否读取/写入本地文件。这里用 trim.file.checkUserACL 做单次校验并缓存，
// 避免列表页对上千首曲目逐条打网关；曲库列表本身只按路径脱敏、不逐条过滤。
const (
	aclCacheTTL = 60 * time.Second
	// 判定为「无权」时只缓存很短时间：实测刚授权完的一次查询可能瞬时返回 false，
	// 随后立即变为 true，缓存一分钟会让用户看到一分钟的 403。
	aclDenyTTL    = 10 * time.Second
	aclCacheLimit = 4096
)

type aclEntry struct {
	allow   bool
	expires time.Time
}

var aclGate struct {
	sync.Mutex
	m     map[string]aclEntry
	lastW time.Time
	lastD time.Time
}

// 测试可替换，避免为了验证「管理员放行 / 普通用户拦截」去伪造 Unix Socket。
var (
	trimAPIAvailable  = trimapi.Available
	checkUserACL      = trimapi.CheckUserACLContext
	getSharedFolders  = trimapi.GetSharedAccessibleFoldersContext
	authorizedPathEnv = store.AuthorizedPaths
)

type sharedRootCall struct {
	done  chan struct{}
	roots []string
	err   error
	ctxOK bool
}

// sharedRootsCache 缓存「应用共享授权目录」的根路径，避免每次 ACL 校验都打网关。
var sharedRootsCache struct {
	sync.Mutex
	roots    []string
	expires  time.Time
	loaded   bool
	inflight *sharedRootCall
}

const sharedRootsTTL = 5 * time.Minute

// sharedRootList 返回应用共享授权目录（不区分用户）。
// 优先用官方 API trim.file.getSharedAccessibleFolders；旧系统不支持/调用失败时，
// 降级到官方注入的环境变量 TRIM_DATA_ACCESSIBLE_PATHS（等价于共享授权目录）。
// normalizeSharedRoot 统一共享根目录写法：绝对路径、正斜杠、去尾斜杠，
// 但保留 Unix 根 "/" 与 Windows 盘根 "C:/"，不能裁成空串或 "C:"。
func normalizeSharedRoot(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "/" {
		return p
	}
	if len(p) == 3 && p[1] == ':' && p[2] == '/' {
		return p
	}
	return strings.TrimRight(p, "/")
}

// sharedRootList 返回应用共享授权目录，以及本次结果是否可用于共享根兜底。
// 仅在官方 API 查询失败（网关抖动/token 失效、旧系统不支持）时降级到环境变量；
// 官方成功返回空列表是权威结果（应用当前确实没有被共享的目录），不能再用
// 可能包含应用私有授权目录的环境变量兜底放行普通用户。降级结果只用于本次请求，
// 不写全局缓存，避免所有普通用户在接下来 5 分钟内被误判 403。
func normalizeSharedRootList(roots []string) []string {
	clean := make([]string, 0, len(roots))
	for _, raw := range roots {
		if p := normalizeSharedRoot(raw); p != "" {
			clean = append(clean, p)
		}
	}
	return clean
}

func sharedRootFallback() []string {
	return normalizeSharedRootList(authorizedPathEnv())
}

func sharedRootList(ctx context.Context) ([]string, bool) {
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	for {
		now := time.Now()
		sharedRootsCache.Lock()
		if sharedRootsCache.loaded && now.Before(sharedRootsCache.expires) {
			out := append([]string(nil), sharedRootsCache.roots...)
			sharedRootsCache.Unlock()
			return out, true
		}
		if call := sharedRootsCache.inflight; call != nil {
			sharedRootsCache.Unlock()
			roots, usable, retry := awaitSharedRootCall(ctx, ctxDone, call)
			if !retry {
				return roots, usable
			}
			continue
		}
		call := &sharedRootCall{done: make(chan struct{})}
		sharedRootsCache.inflight = call
		sharedRootsCache.Unlock()
		return runSharedRootCall(ctx, now, call)
	}
}

func awaitSharedRootCall(ctx context.Context, ctxDone <-chan struct{}, call *sharedRootCall) ([]string, bool, bool) {
	select {
	case <-call.done:
		// 发起者的请求已取消时，结果不可信也不可缓存；等待者用自己的 ctx 重试。
		if !call.ctxOK {
			if ctx != nil && ctx.Err() != nil {
				return sharedRootFallback(), false, false
			}
			return nil, false, true
		}
		roots := append([]string(nil), call.roots...)
		if ctx != nil && ctx.Err() != nil {
			return roots, false, false
		}
		return roots, call.err == nil || len(roots) > 0, false
	case <-ctxDone:
		return sharedRootFallback(), false, false
	}
}

func runSharedRootCall(ctx context.Context, now time.Time, call *sharedRootCall) ([]string, bool) {
	roots, err := getSharedFolders(ctx)
	if err != nil {
		roots = authorizedPathEnv()
	}
	clean := normalizeSharedRootList(roots)
	ctxOK := ctx == nil || ctx.Err() == nil
	// 只有官方查询成功且请求未取消时才写全局缓存。API 失败或请求已取消时
	// 拿到的降级结果（可能为空）不能缓存 5 分钟，否则网关恢复后普通用户仍会
	// 持续 403，直到缓存过期才重新查询。
	if err == nil && ctxOK {
		sharedRootsCache.Lock()
		sharedRootsCache.roots = clean
		sharedRootsCache.expires = now.Add(sharedRootsTTL)
		sharedRootsCache.loaded = true
		sharedRootsCache.Unlock()
	}
	call.roots = append([]string(nil), clean...)
	call.err = err
	call.ctxOK = ctxOK
	sharedRootsCache.Lock()
	if sharedRootsCache.inflight == call {
		sharedRootsCache.inflight = nil
	}
	sharedRootsCache.Unlock()
	close(call.done)

	usable := ctxOK && (err == nil || len(clean) > 0)
	return append([]string(nil), clean...), usable
}

// logicalAclPath 归一化「未解析软链」的逻辑路径：Abs + Clean + Windows 小写，
// 刻意不 EvalSymlinks。它与 aclRealPath 返回的真实路径配对，用来判断逻辑路径
// 是否被软链改写——两边都解析软链会让软链的逻辑/真实路径恒等，比较永远落空。
func logicalAclPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return filepath.ToSlash(p)
}

// sameAclPath 比较两条归一化路径是否相同（不解析软链，仅字面归一）。
func sameAclPath(a, b string) bool {
	return logicalAclPath(a) == logicalAclPath(b)
}

// aclForRequestPath 在 checkUserACL 的多条结果里找出请求路径对应的那一条。
// 老网关可能不回 path 字段，这种情况下只有单条结果时才敢直接采用。
func aclForRequestPath(path string, acls []trimapi.ACL) (trimapi.ACL, bool) {
	for _, a := range acls {
		if strings.TrimSpace(a.Path) != "" && core.AbsEqual(a.Path, path) {
			return a, true
		}
	}
	if len(acls) == 1 && strings.TrimSpace(acls[0].Path) == "" {
		return acls[0], true
	}
	return trimapi.ACL{}, false
}

// underSharedRoot 判断 path 是否落在某个共享授权目录内（含其自身）。
// 交给 store.Relate 统一解析软链、清理路径并用目录身份兜底，避免
// "root/../root/x"、库外软链以及 CIFS/Unicode 归一化路径误判。
func underSharedRoot(path string, roots []string) bool {
	if path == "" {
		return false
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		switch store.Relate(path, root) {
		case store.PathInside, store.PathSame:
			return true
		}
	}
	return false
}

// osCanRead 用应用进程的实际 OS 权限实测路径是否可读。
// 目录需能列出内容（等价于 fs.accessSync R_OK），文件只需能打开。
func osCanRead(path string) bool {
	f, err := os.Open(path) // #nosec G304 G703 -- path 已经过调用方校验，仅做一次只读打开探测
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	if fi.IsDir() {
		_, err = f.Readdirnames(1)
		return err == nil || errors.Is(err, io.EOF)
	}
	return true
}

// aclAllows 返回当前请求的使用用户是否有权读取该路径。
// 网关转发（可信身份头）时按用户校验：管理员与 gateway_admins 白名单直接放行，
// 普通用户在开放 API 不可用或校验失败时失败关闭（拒绝）。本地直连/局域网端口
// 登录保持原有行为，由应用自身登录鉴权保护。
func aclAllows(r *http.Request, path string) bool {
	if path == "" {
		return true
	}
	id, ok := gatewayIdentity(r)
	if !ok {
		return aclLocalIdentity(r)
	}
	if !aclIdentityUsable(id) {
		return false
	}
	// 飞牛管理员（含 gateway_admins 白名单）在 NAS 侧拥有完整文件权限。
	// 早期实现把管理员也按普通用户查 checkUserACL，部分系统授权目录会返回
	// 全 false，导致管理员点「试听核对」反而报「当前用户无权访问该曲目」。
	// 管理员与白名单用户和 GatewayAdmin 的权限语义保持一致，直接放行；
	// 普通用户仍按官方要求逐路径校验。
	if id.IsAdmin || gatewayAllowlisted(id) {
		return true
	}
	uid, ok := aclUserID(id)
	if !ok {
		return false
	}
	if !trimAPIAvailable() {
		// 以前这里直接放行：只要进程本身能读，权限没校验也照给。
		// 现在一律失败关闭，避免「ACL 查不了 = 谁都能读」。
		store.Logf("WARN", "File permission check API unavailable; denied this read")
		return false
	}
	if !aclCachedRead(r.Context(), id.UserID, uid, path) {
		return false
	}
	// 软链真实目标也要过 ACL：逻辑路径在配置根内、目标在根外时，不能只查逻辑路径
	// 就放行。比较的是「未解析软链的逻辑路径」与「解析后的真实路径」，两边都解析
	// 软链会恒等、二次校验永远落空。解析失败（悬空软链、尚未创建的新文件）回退只
	// 校验逻辑路径，不误伤。
	if real, ok := aclRealPath(path); ok && !sameAclPath(real, path) {
		if !aclCachedRead(r.Context(), id.UserID, uid, real) {
			return false
		}
	}
	return true
}

// aclRealPath 解析路径的真实目标路径（展开软链/junction）。解析失败返回 false，
// 调用方回退只校验逻辑路径——尚未创建的新歌词/标签文件本就没有真实目标可查。
func aclRealPath(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	real, err := pathguard.ResolveSymlinks(abs)
	if err != nil {
		return "", false
	}
	return filepath.Clean(real), true
}

// aclLocalIdentity：没有网关身份时，直连请求放行；网关转发但身份缺失则拒绝。
func aclLocalIdentity(r *http.Request) bool {
	if !GatewayTrusted(r) {
		// 本地直连/局域网端口登录，走应用自身身份。
		return true
	}
	// 确实是网关转发的请求、身份头缺失或为空：无法核对，拒绝。
	store.Logf("WARN", "Gateway request has no user identity header; cannot verify file permissions; denied")
	return false
}

// aclIdentityUsable 检查身份里有没有可用的用户 UID 字符串。
func aclIdentityUsable(id GatewayIdentity) bool {
	if id.UserID != "" {
		return true
	}
	store.Logf("WARN", "Gateway request has no user UID; cannot verify file permissions; denied (user: "+id.UserName+")")
	return false
}

// aclUserID 把身份里的用户 ID 解析成网关要的 uid。
func aclUserID(id GatewayIdentity) (int, bool) {
	uid, err := strconv.Atoi(strings.TrimSpace(id.UserID))
	if err == nil && uid > 0 {
		return uid, true
	}
	// 网关明确给了身份，但 UID 缺失/非法：无法校验就不能装作能校验。
	store.Logf("WARN", "Gateway user identity has no valid UID; cannot verify file permissions; denied (user: "+id.UserID+")")
	return 0, false
}

// aclCachedRead 走缓存，未命中就查网关、按共享目录兜底，再写回缓存。
func aclCachedRead(ctx context.Context, userID string, uid int, path string) bool {
	key := userID + "|" + path
	now := time.Now()
	aclGate.Lock()
	if e, hit := aclGate.m[key]; hit && now.Before(e.expires) {
		allow := e.allow
		aclGate.Unlock()
		return allow
	}
	aclGate.Unlock()

	entry, matched := aclQueryRead(ctx, uid, path, now)
	if !matched {
		return false
	}
	allow := entry.Readable
	osFallback := false
	if !allow {
		// 「应用共享授权目录」由管理员授权给应用本身，不区分用户。飞牛的
		// checkUserACL 对这类目录会按用户维度误判为不可读（官方约定：路径
		// 不存在或应用无权读取路径状态时三项全 false）。参考官方应用的做法，
		// 这类目录改以应用进程的实际 OS 权限为准；个人授权目录仍严格沿用 ACL。
		// 只有「在共享授权目录内」且「OS 层确实可读」才放行，避免越权。
		if roots, ok := sharedRootList(ctx); ok && underSharedRoot(path, roots) && osCanRead(path) {
			allow = true
			osFallback = true
		}
	}
	// 请求已经取消/超时的结果不能写缓存：第一次取消请求的 deny 若被记住，
	// 后续正常请求在短 TTL 内会直接 403，连 checkUserACL 都不会重查。
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	return aclRemember(key, allow, osFallback, path, now)
}

// aclQueryRead 查网关 ACL，并在多条结果里挑出请求路径对应的那一条。
func aclQueryRead(ctx context.Context, uid int, path string, now time.Time) (trimapi.ACL, bool) {
	acls, err := checkUserACL(ctx, uid, []string{path})
	if err != nil || len(acls) == 0 {
		msg := errString(err)
		if strings.Contains(msg, "401") {
			msg += "（token 失效：升级/重装后请到应用中心停止再启动，以换取新 token）"
		}
		// 查询失败不能当成「有权限」：宁可让用户看到 403 并重试，
		// 也不能让一个没校验过的用户把文件读走。
		aclLogThrottled(&aclGate.lastW, "WARN", "checkUserACL call failed; cannot verify permissions; denied: "+msg, now)
		return trimapi.ACL{}, false
	}
	entry, matched := aclForRequestPath(path, acls)
	if !matched {
		// 网关乱序或少返回条目时不能拿别的路径的结果凑数：按条目里的 path
		// 精确匹配，匹配不上就按「校验失败」拒绝，绝不按 acls[0] 放行。
		aclLogThrottled(&aclGate.lastW, "WARN", "checkUserACL returned an entry that does not match the requested path; denied: "+path, now)
		return trimapi.ACL{}, false
	}
	return entry, true
}

// aclLogThrottled 每分钟最多一条同类告警，避免并发时刷屏。
func aclLogThrottled(last *time.Time, level, msg string, now time.Time) {
	aclGate.Lock()
	defer aclGate.Unlock()
	if now.Sub(*last) <= time.Minute {
		return
	}
	*last = now
	store.Logf(level, msg)
}

// aclRemember 写入缓存（无权只缓很短时间），并按来源打一条节流日志。
func aclRemember(key string, allow, osFallback bool, path string, now time.Time) bool {
	aclGate.Lock()
	if len(aclGate.m) >= aclCacheLimit {
		aclEvictLocked(now)
	}
	if aclGate.m == nil {
		aclGate.m = make(map[string]aclEntry, 256)
	}
	ttl := aclCacheTTL
	if !allow {
		ttl = aclDenyTTL
	}
	aclGate.m[key] = aclEntry{allow: allow, expires: now.Add(ttl)}
	var last *time.Time
	var level, msg string
	switch {
	case osFallback:
		// 兜底放行不刷屏：每分钟最多一条，便于观察这种误判发生频率。
		// lastW 的读写都在锁内完成，避免并发命中共享根时成为数据竞争。
		last, level = &aclGate.lastW, "INFO"
		msg = "Path is in the app-shared authorized directory; checkUserACL says unreadable but the app process can read it; allowing as official apps do (path: " + path + ")"
	case !allow:
		// 拒绝时不刷屏：每分钟最多一条，方便排查「封面/播放 403 但没日志」
		last, level = &aclGate.lastD, "WARN"
		msg = "checkUserACL says the current user cannot read it, and the app process cannot read it at the OS level either; blocked (path: " + path + ")"
	default:
		aclGate.Unlock()
		return allow
	}
	logIt := now.Sub(*last) > time.Minute
	if logIt {
		*last = now
	}
	aclGate.Unlock()
	if logIt {
		store.Logf(level, msg)
	}
	return allow
}

// aclEvictLocked 在缓存满时先清过期项，仍然满再按过期时间淘汰最旧的四分之一，
// 避免像以前那样整表重建导致所有路径一次性失效、并发打满网关。
func aclEvictLocked(now time.Time) {
	if aclGate.m == nil {
		return
	}
	for k, e := range aclGate.m {
		if now.After(e.expires) {
			delete(aclGate.m, k)
		}
	}
	excess := len(aclGate.m) - aclCacheLimit*3/4
	if excess <= 0 {
		return
	}
	type kv struct {
		k string
		t time.Time
	}
	all := make([]kv, 0, len(aclGate.m))
	for k, e := range aclGate.m {
		all = append(all, kv{k, e.expires})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
	for i := 0; i < excess && i < len(all); i++ {
		delete(aclGate.m, all[i].k)
	}
}

func errString(err error) string {
	if err == nil {
		return "无结果"
	}
	return err.Error()
}

// TrackACLAllows 是逐用户 ACL 的曲目级入口：音频与随行歌词都必须对当前用户可读。
// 歌词接口（/api/preview、/api/lrc/edit 等）曾只校验「路径在音乐库内」，
// 被 /api/lyrics 拒绝的访客换个接口就能读到同一首歌词。
func TrackACLAllows(r *http.Request, rec model.Track) bool {
	if !aclAllows(r, rec.Path) {
		return false
	}
	if rec.LrcPath != "" && !aclAllows(r, rec.LrcPath) {
		return false
	}
	return true
}

// relocateAllowed 在试听路径自愈（库内旧路径失效、按文件名重新定位到新路径）后，
// 按当前用户对新路径复查 ACL。旧路径通过校验不代表同名文件的新位置也有权限：
// 同名文件可能被重定位到当前用户无权访问的目录，直接播放会越权。
func relocateAllowed(r *http.Request, moved string, policy *store.RootPolicy) bool {
	// 新位置既要仍在音乐目录内（防止重定位越出音乐根/软链边界），也要通过当前用户 ACL。
	return policy != nil && policy.CheckLoose(moved).Allow && aclAllows(r, moved)
}
