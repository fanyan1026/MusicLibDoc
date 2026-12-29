// Package httpkit 提供 HTTP 传输层协议工具：JSON 响应编码、统一错误响应体、ETag 与可缓存 JSON 响应（小容量 LRU + 条件 304）
// 与返回值式 handler 适配。
// 只依赖低层错误分类与模型，不读写业务状态、不做鉴权、路由或请求体解析；
// httpapi 负责把这些工具接到具体路由与业务 handler 上。
package httpkit
