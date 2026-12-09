package httpapi

// 网关只读访客的路径脱敏。
//
// 访客能 GET 预览/体检/账本这类只读接口；这些接口原先原样下发部署绝对路径
// （/vol1/1000/音乐、/vol1/@appdata/...），等于把 NAS 的目录结构告诉普通用户。
// 只读接口不能为了脱敏改成管理员专属（访客本来就该看得到列表），所以统一在
// 出口把绝对路径换成最后一段名字，数量/冲突原因等展示字段保持不变。

import (
	"net/http"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// viewerPath 对网关只读访客只保留路径最后一段；管理员/本机登录原样返回。
// 空路径保持为空，避免把 "" 变成 "."。
func viewerPath(r *http.Request, p string) string {
	if p == "" || !GatewayViewer(r) {
		return p
	}
	return filepath.Base(p)
}

// maskViewerPaths 返回脱敏后的**新对象**，不再就地修改入参。
//
// 就地改写的安全性全靠「调用方传进来的是副本」这条注释；一旦某个接口把缓存
// 视图对象直接传进来（曲库视图、organize 预览都有缓存化的趋势），管理员后续
// 请求就会看到被脱敏成 basename 的路径。改成返回副本，把约束写进签名里。
// 只做一层浅拷贝即可：这里只会改顶层的字符串字段，不会碰嵌套结构。
func maskViewerPaths(r *http.Request, o core.Obj, keys ...string) core.Obj {
	if o == nil {
		return nil
	}
	if !GatewayViewer(r) {
		return o
	}
	out := make(core.Obj, len(o))
	for k, v := range o {
		out[k] = v
	}
	for _, k := range keys {
		if s, ok := out[k].(string); ok {
			out[k] = viewerPath(r, s)
		}
	}
	return out
}

// etagUser 给缓存 ETag 提供「用户维度」后缀。
//
// 现在 /api/library、/api/tracks 只区分访客/管理员，不做逐用户过滤，所以同角色
// 内容一致；但一旦改成按 X-Trim-Userid 过滤，ETag 不带用户 ID 就会让同一浏览器
// 换账号后命中旧 304。提前把身份编进去，比事后补丁安全：内容相同只是少复用缓存，
// 内容不同时绝不会串号。没有网关身份（本机直连）返回空串，保持原来的标签。
func etagUser(r *http.Request) string {
	id, ok := gatewayIdentity(r)
	if !ok || id.UserID == "" {
		return ""
	}
	return "u" + id.UserID
}
