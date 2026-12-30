// Package readmodel 承载曲库展示视图与访客/配置脱敏投影。
//
// 这里只放纯读模型：视图 DTO、JSON 对象与类型化视图之间的转换、访客路径裁剪、
// 配置与任务快照投影。包内不访问仓储、不写文件、不回引 app/httpapi/jobs/store/scan；
// 视图缓存与构建编排留在 internal/app，本包只提供无状态投影函数。
package readmodel
