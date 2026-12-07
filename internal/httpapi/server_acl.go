package httpapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// 官方要求：拿到授权路径和应用账号 ACL 后，仍要按「当前使用用户」的权限决定
// 是否展示/读取/写入。这里用 trim.file.checkUserACL 做单次校验并缓存，
// 避免列表页对上千首曲目逐条打网关。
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
	checkUserACL      = trimapi.CheckUserACL
	getSharedFolders  = trimapi.GetSharedAccessibleFolders
	authorizedPathEnv = store.AuthorizedPaths
)

// sharedRootsCache 缓存「应用共享授权目录」的根路径，避免每次 ACL 校验都打网关。
var sharedRootsCache struct {
	sync.Mutex
	roots   []string
	expires time.Time
}

const sharedRootsTTL = 5 * time.Minute

// sharedRootList 返回应用共享授权目录（不区分用户）。
// 优先用官方 API trim.file.getSharedAccessibleFolders；旧系统不支持/调用失败时，
// 降级到官方注入的环境变量 TRIM_DATA_ACCESSIBLE_PATHS（等价于共享授权目录）。
func sharedRootList() []string {
	now := time.Now()
	sharedRootsCache.Lock()
	if now.Before(sharedRootsCache.expires) && len(sharedRootsCache.roots) > 0 {
		out := append([]string(nil), sharedRootsCache.roots...)
		sharedRootsCache.Unlock()
		return out
	}
	sharedRootsCache.Unlock()

	roots, err := getSharedFolders()
	if err != nil || len(roots) == 0 {
		roots = authorizedPathEnv()
	}
	// 去掉尾部斜杠，便于 underRoot 做前缀匹配。
	clean := make([]string, 0, len(roots))
	for _, p := range roots {
		p = strings.TrimSpace(p)
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		clean = append(clean, strings.TrimRight(p, "/"))
	}

	sharedRootsCache.Lock()
	sharedRootsCache.roots = clean
	sharedRootsCache.expires = now.Add(sharedRootsTTL)
	sharedRootsCache.Unlock()
	return append([]string(nil), clean...)
}

// underSharedRoot 判断 path 是否落在某个共享授权目录内（含其自身）。
// 路径统一切成正斜杠再比较，兼容 Windows 本地测试与 NAS 上的 Unix 路径。
func underSharedRoot(path string, roots []string) bool {
	p := filepath.ToSlash(path)
	for _, root := range roots {
		r := filepath.ToSlash(root)
		if p == r || strings.HasPrefix(p, r+"/") {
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
// 只在网关转发（可信身份头）且开放 API 可用时生效；本地直连/局域网端口登录、
// 或者 API 不可用时返回 true，保持原有行为，避免把自己锁在门外。
func aclAllows(r *http.Request, path string) bool {
	if path == "" {
		return true
	}
	id, ok := gatewayIdentity(r)
	if !ok || id.UserID == "" {
		return true
	}
	// 飞牛管理员（含 gateway_admins 白名单）在 NAS 侧拥有完整文件权限。
	// 早期实现把管理员也按普通用户查 checkUserACL，部分系统授权目录会返回
	// 全 false，导致管理员点「试听核对」反而报「当前用户无权访问该曲目」。
	// 管理员与白名单用户和 GatewayAdmin 的权限语义保持一致，直接放行；
	// 普通用户仍按官方要求逐路径校验。
	if id.IsAdmin || gatewayAllowlisted(id) {
		return true
	}
	uid, err := strconv.Atoi(strings.TrimSpace(id.UserID))
	if err != nil || uid <= 0 {
		return true
	}
	if !trimAPIAvailable() {
		return true
	}

	key := id.UserID + "|" + path
	now := time.Now()
	aclGate.Lock()
	if e, hit := aclGate.m[key]; hit && now.Before(e.expires) {
		allow := e.allow
		aclGate.Unlock()
		return allow
	}
	aclGate.Unlock()

	acls, err := checkUserACL(uid, []string{path})
	if err != nil || len(acls) == 0 {
		msg := errString(err)
		if strings.Contains(msg, "401") {
			msg += "（token 失效：升级/重装后请到应用中心停止再启动，以换取新 token）"
		}
		aclGate.Lock()
		if now.Sub(aclGate.lastW) > time.Minute {
			aclGate.lastW = now
			store.Logf("WARN", "checkUserACL 调用失败，本次按 OS 权限放行："+msg)
		}
		aclGate.Unlock()
		return true
	}

	allow := acls[0].Readable
	osFallback := false
	if !allow {
		// 「应用共享授权目录」由管理员授权给应用本身，不区分用户。飞牛的
		// checkUserACL 对这类目录会按用户维度误判为不可读（官方约定：路径
		// 不存在或应用无权读取路径状态时三项全 false）。参考官方应用的做法，
		// 这类目录改以应用进程的实际 OS 权限为准；个人授权目录仍严格沿用 ACL。
		// 只有「在共享授权目录内」且「OS 层确实可读」才放行，避免越权。
		if underSharedRoot(path, sharedRootList()) && osCanRead(path) {
			allow = true
			osFallback = true
		}
	}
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
	if osFallback {
		aclGate.Unlock()
		// 兜底放行不刷屏：每分钟最多一条，便于观察这种误判发生频率。
		if now.Sub(aclGate.lastW) > time.Minute {
			aclGate.lastW = now
			store.Logf("INFO", "路径位于应用共享授权目录，checkUserACL 返回不可读但应用进程可实际读取，按官方应用做法放行（路径："+path+"）")
		}
		return allow
	}
	if !allow {
		// 拒绝时不刷屏：每分钟最多一条，方便排查「封面/播放 403 但没日志」
		var logIt bool
		if now.Sub(aclGate.lastD) > time.Minute {
			aclGate.lastD = now
			logIt = true
		}
		aclGate.Unlock()
		if logIt {
			store.Logf("WARN", "checkUserACL 判定当前用户无权读取，且应用进程 OS 层也不可读，已拦截（路径："+path+"）")
		}
		return allow
	}
	aclGate.Unlock()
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

// relocateAllowed 在试听路径自愈（库内旧路径失效、按文件名重新定位到新路径）后，
// 按当前用户对新路径复查 ACL。旧路径通过校验不代表同名文件的新位置也有权限：
// 同名文件可能被重定位到当前用户无权访问的目录，直接播放会越权。
func relocateAllowed(r *http.Request, moved string) bool {
	return aclAllows(r, moved)
}
