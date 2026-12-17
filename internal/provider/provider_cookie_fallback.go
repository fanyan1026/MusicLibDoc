package provider

// Cookie 失效时的降级：带 Cookie 被平台拒绝（3xx 跳登录页、401/403 风控页）时，
// 用空 Cookie 再试一次，仍失败才把带 Cookie 的原始错误抛给上层。
//
// 为什么只降这几类：429 是限流，匿名请求被限得更狠，降级等于往枪口上撞；
// 其它 4xx（参数错、id 不存在）与 Cookie 无关，重试只是白打一次。
//
// 降级成功不缓存状态：下一次请求照常先带 Cookie，失败再降。否则一次风控会让
// 整个任务都用匿名身份，反而更容易被限流。

import (
	"context"
	"errors"
	"fmt"
	"strconv"
)

// authErr 表示「带 Cookie 时被平台挡在门外」。status 为 0 表示拿不到状态码
// （例如响应体被中间设备改写成登录页且状态码丢了）。
type authErr struct {
	status int
	msg    string
}

func (e *authErr) Error() string { return e.msg }

// isAuthErr 判断是否属于「值得换空 Cookie 再试一次」的失败。
func isAuthErr(err error) bool {
	var e *authErr
	return errors.As(err, &e)
}

// authFailure 按状态码造一个 authErr；3xx 带 Location 方便查接口有没有改道。
func authFailure(status int, msg string) error {
	return &authErr{status: status, msg: msg}
}

// redirectErr 处理 3xx：入口返回 302 登录页/跳转页时，上层只会看到「JSON 解析失败」，
// 所以这里直接带上 Location 报错，并允许上层换空 Cookie 重试。
func redirectErr(ctx context.Context, status int, location string) error {
	countHTTP(ctx, "redirect")
	return authFailure(status, fmt.Sprintf("HTTP %d 重定向（Location: %s），接口入口可能已变更或被风控拦截",
		status, location))
}

// deniedErr 处理 401/403：这类状态码通常是风控或登录态失效，允许降级重试。
func deniedErr(ctx context.Context, status int) error {
	countHTTP(ctx, "redirect")
	return authFailure(status, "HTTP "+strconv.Itoa(status)+"，平台拒绝了这次请求（可能被风控或登录态失效）")
}

// retryWithoutCookie 是降级的唯一实现点：带 Cookie 的请求失败且属于鉴权类错误时，
// 用空 Cookie 再打一次，成功就返回空 Cookie 的结果，失败仍返回带 Cookie 时的错误。
func retryWithoutCookie(ctx context.Context, cookie string, body []byte, err error,
	retry func() ([]byte, error)) ([]byte, error) {
	if err == nil || cookie == "" || !isAuthErr(err) {
		return body, err
	}
	b, e := retry()
	if e != nil {
		// 保留带 Cookie 时的错误：它是「这条 Cookie 现在不好用」的直接证据。
		return nil, err
	}
	countHTTP(ctx, "nocookie")
	return b, nil
}
