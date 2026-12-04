package httpapi

import (
	"net/http"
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
	uid, err := strconv.Atoi(strings.TrimSpace(id.UserID))
	if err != nil || uid <= 0 {
		return true
	}
	if !trimapi.Available() {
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

	acls, err := trimapi.CheckUserACL(uid, []string{path})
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
	if !allow {
		// 拒绝时不刷屏：每分钟最多一条，方便排查「封面/播放 403 但没日志」
		var logIt bool
		if now.Sub(aclGate.lastD) > time.Minute {
			aclGate.lastD = now
			logIt = true
		}
		aclGate.Unlock()
		if logIt {
			store.Logf("WARN", "checkUserACL 判定当前用户无权读取，已按官方要求拦截（路径："+path+"）")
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
