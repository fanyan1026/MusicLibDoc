# 前端源码分段说明

运行时的 `web/app.js` 是**拼接产物**，不要直接编辑。真正的源码在这里，按功能域分段：

| 文件 | 内容 |
|---|---|
| `00-i18n.js` | 文案字典（单独产出 `web/i18n.js`，不拼进 `app.js`） |
| `00-state.js` | 全局状态 `S`、字段清单 `STATE_SCHEMA`、模式快照/还原、`setState`、调试自检、`MLD` 命名空间与初始化注册表 |
| `01-core.js` | `$`/`$$`、主题、`esc`、`api()`、`mediaUrl`、notice、toast；暴露 `MLD.dom` / `MLD.net` / `MLD.ui` |
| `02-library.js` | 配置/状态/曲库加载、统计面板、曲目结果列表；暴露 `MLD.library` |
| `03-dir-tree.js` | 目录视图：目录树、折叠、目录内曲目、目录标签编辑；暴露 `MLD.tree` |
| `04a-selection.js` | 选中状态、局部回写、批量标记、专辑标记 |
| `04b-main-render.js` | `renderMain`、类目统计、类目菜单、菜单按钮 |
| `04c-album-actions.js` | 专辑状态/卡片动作、问题码选择、打开处理计划 |
| `04d1-tool-actions.js` | 当前列表全选、工具动作栏 |
| `04d2-album-badges.js` | 专辑问题标签、名称附注、匹配状态徽标 |
| `05-album-detail.js` | 专辑列表与详情、曲目卡片、内联写入/导出；暴露 `MLD.detail`，`confirmDo` 走 `MLD.ui` |
| `06a-actions-core.js` | 任务启动、内联写入/标记、可修动作、dry-run 与查询任务 |
| `06b-download-fix.js` | 专辑辅助查询、下载预览与执行、专辑修复、单曲重命名、候选弹窗任务 |
| `06c-actions-album.js` | 专辑匹配/核对、快速修复、批量修复 |
| `06d-actions-auto.js` | 确认建议版本、自动处理、标签预览与批量刮削 |
| `06e1-version-search.js` | 版本手动查询条：表单渲染与按钮/回车绑定 |
| `06e2-unmatch.js` | 取消专辑平台匹配：确认、提交与局部刷新 |
| `06e3-version-picker.js` | 版本候选查询、列表渲染与按钮绑定 |
| `06e4-version-pick.js` | 选版提交：禁用按钮、记录映射、刷新与下载预览衔接 |
| `07-modal.js` | 弹窗、候选对比、元数据编辑器、试听；暴露 `MLD.ui` 的弹窗与候选/编辑/试听入口 |
| `08-jobs.js` | 任务列表、轮询、任务详情；暴露 `MLD.jobs` |
| `09-settings.js` | 刷新与自动刷新、操作记录、试听/封面缓存、通知预校验、目录访问体检、`openDrawer` 总装；暴露 `MLD.settings` |
| `09a-tools.js` | 地区类别表与整理分类层、待整理工作台外壳、抽屉开关；暴露 `MLD.tools` |
| `09a2-services.js` | 接口状态与体检、Cookie 状态、网络诊断、歌手别名、CUE 扫描/补标签/分割；暴露 `MLD.services` |
| `09b-organize.js` | 自动整理：只读预览、判定徽标、单首/整张标签编辑、执行与结果统计；暴露 `MLD.organize` |
| `09c-intake.js` | 最近入库工作台：待确认/已确认、改路径、标记、整张操作、撤销；暴露 `MLD.intake` |
| `09d-regions.js` | 命名风格预设与反推、地区识别结果、自动判定/归类/忘记；暴露 `MLD.regions` |
| `09e-settings-save.js` | 设置保存与回读提示、全自动整理弹窗；暴露 `MLD.pages.settings` |
| `09f-about.js` | 版本检查、关于面板、运行时长；暴露 `MLD.about` |
| `10a-bind-menu.js` | 顶部“更多工具”菜单动作；暴露 `MLD.nav.bindMenuActions` |
| `10b1-events-main.js` | 主界面与工具页事件：统计卡、抽屉、侧栏、工具页、待整理/地区表 |
| `10b2-events-settings.js` | 整理预览、设置与服务事件：标签编辑器、探测、Cookie、通知、密码、缓存、别名 |
| `10b3-events-jobs.js` | 任务、弹窗与全局事件：扫描、选择、任务详情、Esc、复制、模式切换 |
| `10b4-bind-events.js` | 事件绑定编排：按原顺序调用 main/settings/jobs 三个域 |
| `99-boot.js` | 启动编排：health 检查、初始化钩子、首屏数据加载 |

## 为什么这么拆

- **分段仍按 `CUTS` 顺序拼接**，不靠文件名字典序；`99-boot.js` 固定放最后。
- **页面入口/事件模块用 IIFE + `MLD` 暴露**：内部函数留在模块作用域，跨模块调用走
  `MLD.dom` / `MLD.net` / `MLD.pages` / `MLD.about` / `MLD.nav` / `MLD.events`。
- **04/06 先做物理切分 + 命名空间挂载**：函数仍保留顶层声明，旧调用点无需改动；
  04/06 内部高频跨文件调用已切到 `MLD.main` / `MLD.actions`，其余旧调用点继续渐进迁移。
- **05/09 也已挂命名空间**：`05` 暴露 `MLD.detail` 与 `MLD.ui.confirmDo`，`09` 暴露
  `MLD.settings`；`02/03/07/08/09a/09a2/09b/09c/09d` 分别暴露 `MLD.library` / `MLD.tree` /
  `MLD.ui` / `MLD.jobs` / `MLD.tools` / `MLD.services` / `MLD.organize` / `MLD.intake` /
  `MLD.regions`。`09a`~`09d` 之间的互调也已切到对应命名空间；`02/03/07/08` 的跨文件调用已切到
  `MLD.library` / `MLD.tree` / `MLD.ui` / `MLD.jobs` / `MLD.detail` / `MLD.actions` /
  `MLD.main` / `MLD.net` / `MLD.settings`。`09e`、`09f`、`10a`、`10b1`~`10b3`、`99-boot`
  的跨模块调用也统一走 `MLD`，事件模块内部只保留各自的绑定逻辑。旧全局入口继续保留，便于逐点回退。
- **渐进迁移**：旧调用点仍可使用全局 `S` / `$` / `api`，新模块只依赖 `MLD`；
  等旧调用点清零后再考虑 ES module + bundler。
- **不引入构建依赖**：当前仍只用仓库已有的 python3；ES module 阶段再评估 esbuild。

## 改代码的流程

1. 只编辑 `web-src/NN-*.js`，不要再动 `web/app.js`；
2. 跑 `python tools/build_web.py`（或 `make web`）拼回 `web/app.js`；
3. `python tools/build_web.py --check` 可随时校验两者是否一致；
4. `tools/build_fpk.py --build` 打包前会自动 `--check`，不一致直接报错，不会打出旧前端。

## 切点规则

切点必须是**顶层函数定义**（`function xxx(` 或 `async function xxx(`，允许前导空格）。
`tools/split_web.py` 里的 `CUTS` 就是这份切点表，重新切分需要 `--force`。

`09-settings.js` 与 `09a`、`09a2`、`09b`~`09d` 是从同一个巨石文件按**连续区间**切开的，切点用
`@line:` 段落标题定位（`/* ---------------- 地区类别表 ----------------` 等）。
这类纯搬家的切分必须保持原有顺序，拼回去的 `app.js` 要与切分前**逐字节一致**。

新增功能时：优先加到语义匹配的那一段；只有确实开了新领域才新增 `NN-*.js`，
并同步更新 `CUTS`（否则重新切分会丢掉新文件里的内容）。
