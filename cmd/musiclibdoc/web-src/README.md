# 前端源码分段说明

运行时的 `web/app.js` 是**拼接产物**，不要直接编辑。真正的源码在这里，按功能域分段：

| 文件 | 内容 | 行数 |
|---|---|---|
| `00-state.js` | 全局状态 `S`、字段清单 `STATE_SCHEMA`、模式快照/还原、`setState`、调试自检 | 188 |
| `01-core.js` | `$`/`$$`、全局状态 `S`、主题、`esc`、`api()`、`mediaUrl`、notice、toast | 257 |
| `02-library.js` | 配置/状态/曲库加载、统计面板、曲目结果列表 | 329 |
| `03-dir-tree.js` | 目录视图：目录树、折叠、目录内曲目、目录标签编辑 | 403 |
| `04-main-view.js` | 选择态、主视图渲染、菜单、专辑卡片、分页、网格 | 524 |
| `05-album-detail.js` | 专辑列表与详情、曲目卡片、内联写入/导出 | 436 |
| `06-actions.js` | 任务启动、批量修复/匹配、下载流程、专辑修复 | 913 |
| `07-modal.js` | 弹窗、候选对比、元数据编辑器、试听 | 626 |
| `08-jobs.js` | 任务列表、轮询、任务详情 | 402 |
| `09-settings.js` | 刷新、缓存、通知、目录探测、抽屉、平台健康、Cookie、网络 | 563 |
| `10-init.js` | 保存配置、自动刮削弹窗、事件绑定、版本与关于面板 | 574 |

## 为什么这么拆

- **物理分文件，逻辑仍是同一个作用域**：拼接时不插入任何内容、不重排，所以
  全局 `S`、函数之间的相互调用、`window` 上的挂载全部保持原样。
- **运行时产物零变化**：`web/app.js` 与拆分前**逐字节一致**（`tools/build_web.py --check`
  用 sha256 校验），因此 `//go:embed web/*` 与基于 app.js 哈希的前端缓存键都不用改。
- **不引入构建依赖**：只用仓库已有的 python3，不引 node/npm/esbuild。

## 改代码的流程

1. 只编辑 `web-src/NN-*.js`，不要再动 `web/app.js`；
2. 跑 `python tools/build_web.py`（或 `make web`）拼回 `web/app.js`；
3. `python tools/build_web.py --check` 可随时校验两者是否一致；
4. `tools/build_fpk.py --build` 打包前会自动 `--check`，不一致直接报错，不会打出旧前端。

## 切点规则

切点必须是**顶层函数定义**（`function xxx(` 或 `async function xxx(`，允许前导空格）。
`tools/split_web.py` 里的 `CUTS` 就是这份切点表，重新切分需要 `--force`。

新增功能时：优先加到语义匹配的那一段；只有确实开了新领域才新增 `NN-*.js`，
并同步更新 `CUTS`（否则重新切分会丢掉新文件里的内容）。
