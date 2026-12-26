// Package trimapi 是飞牛开放 API 的最小后端客户端，只实现当前应用声明过的
// api-scope（trim.file.userAcl）。按官方文档：
//   - 端点：POST http://unix/api/v1/trimapp
//   - 必须走 Unix Socket /var/run/trim_open_gateway_apiscope.socket
//   - Authorization: Bearer $TRIM_API_TOKEN（系统注入，不可持久化、不可下发前端）
//   - 请求体 {reqId, req, appName, data}，响应 {reqId, code, msg, data}，code=0 成功
package trimapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

const (
	appName = "MusicLibDoc"

	// 飞牛 fnOS 的本地开放 API 入口，固定走本机 Unix Socket 代理。
	trimAppEndpoint = "http://localhost/api/v1/trimapp"

	// 飞牛开放 API 走 Unix Socket，单次请求 3 秒足够；连接池空闲 90 秒回收。
	trimAPIHTTPTimeout     = 3 * time.Second
	trimAPIIdleConnTimeout = 90 * time.Second
	// 单次响应正文上限，防止异常/被劫持的网关返回无限流把进程内存打满。
	trimAPIMaxResponseBytes = 8 << 20
)

// defaultDial 是生产默认的拨号实现：按 Unix Socket 拨号。
// 抽成具名函数（而不是写在 var 里的匿名闭包）是为了测试能直接跑一遍默认实现——
// 否则测试永远替换掉它，默认值写错也无人发现。
func defaultDial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", SocketPath)
}

// defaultSocketExists 是生产默认的 socket 存在性检查。
func defaultSocketExists() bool {
	_, err := os.Stat(SocketPath)
	return err == nil
}

var (
	// SocketPath 是官方约定位置；声明为变量以便测试替换。
	SocketPath = "/var/run/trim_open_gateway_apiscope.socket"
	// dialFunc 默认按 Unix Socket 拨号；测试可换成 TCP 回环，避免依赖 unix domain socket。
	dialFunc = defaultDial
	// socketExists 供测试绕过真实 socket 存在性检查。
	socketExists = defaultSocketExists
)

// ACL 是 trim.file.checkUserACL 单条路径的结果。
type ACL struct {
	Path      string `json:"path"`
	Readable  bool   `json:"readable"`
	Writable  bool   `json:"writable"`
	Deletable bool   `json:"deletable"`
}

type request struct {
	ReqID   string      `json:"reqId"`
	Req     string      `json:"req"`
	AppName string      `json:"appName"`
	Data    interface{} `json:"data"`
}

type response struct {
	ReqID string          `json:"reqId"`
	Code  int             `json:"code"`
	Msg   string          `json:"msg"`
	Data  json.RawMessage `json:"data"`
}

func token() string { return strings.TrimSpace(os.Getenv(envkeys.TrimAPIToken)) }

// Available 表示当前环境是否具备调用条件（token 存在、socket 存在）。
// 不具备时调用方应降级为「按 OS 权限处理」，而不是拒绝服务。
func Available() bool {
	if token() == "" {
		return false
	}
	return socketExists()
}

// 整个进程只用一个 client：以前每次 call 都新建 Transport、用完即弃，
// 空闲连接池里的 readLoop goroutine 会一直持有 unix socket，Transport 也
// 无法被回收。ACL 校验（每个 uid+路径一次）长期跑下来 fd/goroutine 单调增长，
// 最终 EMFILE 让所有权限校验失败、整站 403，只能重启恢复。
var (
	clientOnce   sync.Once
	sharedClient *http.Client
)

func client() *http.Client {
	clientOnce.Do(func() {
		sharedClient = &http.Client{
			Timeout: trimAPIHTTPTimeout,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialFunc(ctx)
				},
				MaxIdleConns:        8,
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     trimAPIIdleConnTimeout,
			},
		}
	})
	return sharedClient
}

func newReqID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func call(req string, data interface{}, out interface{}) error {
	return callCtx(context.Background(), req, data, out)
}

func callCtx(ctx context.Context, req string, data interface{}, out interface{}) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !Available() {
		return errors.New("开放 API 不可用（缺少 TRIM_API_TOKEN 或网关 socket）")
	}
	reqID := newReqID()
	body, err := json.Marshal(request{ReqID: reqID, Req: req, AppName: appName, Data: data})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, trimAppEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token())
	resp, err := client().Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("开放 API 返回 HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, trimAPIMaxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > trimAPIMaxResponseBytes {
		return fmt.Errorf("开放 API 响应超过 %d MiB 上限", trimAPIMaxResponseBytes>>20)
	}
	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	// 网关返回业务错误时可能不回显 reqId：优先透出真实 code/msg；若响应带了
	// 非空 reqId 却和请求不一致，仍按不可信响应拒绝，避免把迟到/串包当结果。
	if r.Code != 0 && (r.ReqID == "" || r.ReqID == reqID) {
		return fmt.Errorf("开放 API 错误 code=%d msg=%s", r.Code, r.Msg)
	}
	if r.ReqID != reqID {
		return fmt.Errorf("开放 API 响应 reqId 不匹配（请求 %s，响应 %q）", reqID, r.ReqID)
	}
	if out == nil || len(r.Data) == 0 {
		return nil
	}
	return json.Unmarshal(r.Data, out)
}

// CheckUserACL 按当前使用用户的 uid 检查路径权限。
// 路径不存在或应用无权读取路径状态时，飞牛会返回三项全 false。
func CheckUserACL(uid int, paths []string) ([]ACL, error) {
	return CheckUserACLContext(context.Background(), uid, paths)
}

// CheckUserACLContext 与 CheckUserACL 相同，但允许调用方传入请求上下文：
// 浏览器断开或请求取消时立即停止等待慢盘 ACL 查询。
func CheckUserACLContext(ctx context.Context, uid int, paths []string) ([]ACL, error) {
	if uid <= 0 || len(paths) == 0 {
		return nil, errors.New("checkUserACL 需要有效 uid 与路径")
	}
	var acls []ACL
	err := callCtx(ctx, "trim.file.checkUserACL", map[string]interface{}{"uid": uid, "path": paths}, &acls)
	return acls, err
}

// GetSharedAccessibleFolders 返回「应用共享授权目录」（管理员在应用中心授权，
// 不区分用户）。飞牛官方约定：这类目录的 ACL 可能按用户误判为不可读，
// 应以应用进程的实际文件系统权限为准。旧系统可能不支持该接口，
// 调用失败时调用方应降级到环境变量 TRIM_DATA_ACCESSIBLE_PATHS。
func GetSharedAccessibleFolders() ([]string, error) {
	return GetSharedAccessibleFoldersContext(context.Background())
}

// GetSharedAccessibleFoldersContext 与 GetSharedAccessibleFolders 相同，支持 ctx 取消。
func GetSharedAccessibleFoldersContext(ctx context.Context) ([]string, error) {
	var r struct {
		Paths []string `json:"paths"`
	}
	err := callCtx(ctx, "trim.file.getSharedAccessibleFolders", map[string]interface{}{}, &r)
	return r.Paths, err
}
