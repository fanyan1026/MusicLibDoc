# 架构说明

## 总览

```text
浏览器 / 飞牛桌面 iframe
        │
        ▼
飞牛统一网关 /app/MusicLibDoc/
        │  app.sock
        ▼
MusicLibDoc（Go 单文件）
├── HTTP API / 静态页面
├── 扫描与检测
├── 歌词源适配（LRCLIB / 网易云 / QQ 音乐）
├── 候选打分与选择
├── 本地修复与内嵌歌词
├── 后台任务队列
└── 数据目录
    ├── config.json
    ├── tracks.json
    ├── backups/
    └── MusicLibDoc.log
        │
        ▼
NAS 音乐库（只读写配置范围内的音频 / .lrc）
```

## 为什么是 Go 单文件

- NAS 上不需要 Python 运行时和第三方库。
- 部署只有一个二进制，升级和回滚简单。
- 前端通过 `go:embed` 打进二进制，静态资源和版本绑定。
- 默认不监听公网；FPK 下通过 Unix Socket 接入飞牛网关。

## 源码分层

运行时仍是单个二进制，但源码按依赖方向拆成四层，编译期由包边界强制执行：

| 层 | 位置 | 职责 | 允许依赖 |
|---|---|---|---|
| 纯算法 | `internal/core` | 歌词解析、繁简转换、拼音相似度、匹配打分、通用取值 | 仅标准库 |
| 状态 | `internal/store` | 路径、配置/曲库读写、会话码、备份、缓存与锁 | `core` |
| 外部源 | `internal/provider` | LRCLIB / 网易云 / QQ 音乐 HTTP 请求、封面与歌手查询 | `core`、`store` |
| 装配与编排 | 根目录 `package main` | 扫描、任务队列、修复、HTTP 适配、命令行入口 | 以上三层 |

`main` 包中的 `compat_*.go` 是兼容层：保留旧的函数名和类型名，把调用委托给新包。这样业务代码与回归测试不需要一次性改完所有调用点；新代码应直接引用 `core/store/provider` 的导出 API，不再扩充兼容层。

跨层依赖只有两个显式注入点：`core.EnsureLyric` 由 `provider` 实现，`provider.ArtistNormKey` 由扫描层的归一化规则注入。除此之外没有反向依赖。

大文件按职责进一步拆分：`jobs_*.go`（队列/查询/任务）、`scan_*.go`（命名/艺人/检测/扫描）、`albummeta_*.go`（网络/规则/接口）、`server_*.go`（鉴权/工具/网关），`main.go` 只负责参数解析、一次性管理动作和服务装配。

## 启动路径

### FPK

`fpk/cmd/main` 负责启动 / 停止 / 状态检查：

- 读取 `$TRIM_PKGVAR/port`，非法值回退 `8899`。
- 监听 `$TRIM_APPDEST/app.sock`。
- 数据目录为 `$TRIM_PKGVAR`。
- 进程 PID 写入 `$TRIM_PKGVAR/app.pid`，启动脚本输出写入 `$TRIM_PKGVAR/server.log`，应用日志写入 `$TRIM_PKGVAR/MusicLibDoc.log`。

### 直接运行

`main.go` 支持 `--port`、`--data-dir`、`--socket`、`--serve` 等参数，默认数据目录为可执行文件旁的 `data/`。

## 网关与鉴权

- 桌面入口通过飞牛统一网关 `/app/MusicLibDoc/` 打开。
- 网关请求会带 `X-Trim-Userid`；应用只在确认请求来自 Unix Socket 时信任该头。
- 网关内直接使用飞牛登录身份，不要求重复登录乐库医生。
- 局域网直连 `http://NAS:8899` 仍使用应用自己的管理员账号 / 密码会话。
- 会话 Cookie `ld_sess`，24 小时空闲失效。

## 数据模型

`config.json` 保存配置；`tracks.json` 保存曲库索引。两者与旧 Python 版结构兼容，便于迁移。

曲目记录主要字段：

- `id`、`path`、`rel`、`name`
- `title`、`artist`、`album`、`duration`
- `lrc_path`、`lrc_name`、`lrc_encoding`、`lrc_lines`
- `album_id`、`artist_id`、`artist_aliases`
- `issues`、`status`、`fixed_actions`
- `manual` / `perfect` / `verify` 等人工标记

## 任务队列

`jobs_*.go` 提供：

- 扫描
- 下载 / 匹配歌词
- 一键修复 / 批量修复
- 全自动整理
- 核对歌词内容
- 试听缓存相关任务

任务有状态、进度、日志、汇总和取消。写入类任务默认先备份，失败时记录原因并继续处理其他曲目。

## 匹配流程

1. 扫描阶段读取音频标签、时长和同名 `.lrc`。
2. 候选阶段向已启用的歌词源发起搜索。
3. `choose.go` 按标题、歌手、专辑、时长、语言版本等维度打分。
4. 低于 `min_match_score` 的候选不自动写入。
5. 平台专辑能定位到单曲槽位时优先使用槽位歌词；否则回退搜索择优。
6. 写入前备份，写入后复检并保留人工标记。

## 路径安全

- `music_dirs` 必须是存在的绝对路径，不能是根目录。
- 音频、歌词、封面、试听缓存路径都必须在音乐库目录内。
- 符号链接会解析后校验，指向音乐库外则拒绝。
- 改名失败会回滚音频，避免留下指向旧路径的记录。

## 前端

`web/index.html`、`web/app.js`、`web/style.css` 组成单页界面，通过 `go:embed` 打进二进制。界面支持：

- 飞牛 iframe 内嵌窗口
- 浅色 / 深色 / 自动 / 跟随系统
- 桌面与窄屏断点
- 设置抽屉、任务详情、候选弹窗、歌词预览 / 编辑

## 已知边界

- 飞牛音乐、网易云、QQ 音乐的接口和风控会变化，匹配失败时需要看日志和接口体检。
- 歌词匹配是启发式打分，不保证 100% 正确；批量写入前建议先小范围试跑。
- 纯音乐、DJ 串烧、现场版、剪辑版等特殊曲目可能需要人工核对或标记。
- 应用不提供公网鉴权层；公网暴露需要额外的反向代理和安全策略。
