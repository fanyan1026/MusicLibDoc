# 前端源码分段说明

运行时的形态是**原生 ES module**：`python tools/build_web.py` 把这里的每段源码生成
`web/native/NN-*.esm.js` 与入口 `web/native/app.mjs`，靠 import 图决定加载顺序；
`00-i18n.js` 单独产出 `web/i18n.js`。真正的源码在这里，按功能域分段，不要直接编辑产物。

拼接形态（旧 `web/app.js` + `web/classic.html`）已退场：不进 `go:embed`、不进版本库，
只有本地对照时才用 `python tools/build_web.py --classic` 生成。下文凡提到「拼接产物」的
段落都属于该历史形态，规则仍适用于 `--classic`。

| 文件 | 内容 |
|---|---|
| `00-i18n.js` | 文案字典（单独产出 `web/i18n.js`，不进任何业务产物） |
| `00-state.js` | 状态对象 `S`、`MLD` 初始化注册表与共享状态槽；暴露 `MLD.state` / `MLD.init` / `MLD.shared` |
| `00-state2-schema.js` | 字段登记 `STATE_SCHEMA`、模式快照/还原、`setState`、调试自检；暴露 `MLD.stateApi` |
| `01-core.js` | `$`/`$$`、`esc`、`api()`、`mediaUrl`、notice、toast；暴露 `MLD.dom` / `MLD.net` / `MLD.ui` / `MLD.core` |
| `01a-theme.js` | 液态玻璃外观「自动/跟随系统/浅色/深色」：偏好读取、解析、应用、定时切换；挂到 `MLD.core` |
| `02-library.js` | 配置/状态/曲库骨架加载与单张曲目补拉；暴露 `MLD.library` |
| `02b3-library-tracks-load.js` | 曲目全量 `/api/tracks` 按需加载：共用请求、等待队列与占位重绘 |
| `02a-library-stats.js` | 顶栏统计、类目口径、统计页入口 |
| `02b-library-tracks.js` | 曲目行 HTML 与行内动作分发；统计页、目录页共用；暴露 `MLD.library.statRowHtml` / `handleTrackTool` |
| `02b1-library-track-stats.js` | 统计页曲目列表：类目口径、范围提示、勾选与返回/切专辑 |
| `02b2-library-dir-tracks.js` | 目录页曲目列表：按真实路径取歌、目录内搜索与返回目录树 |
| `03-dir-tree.js` | 目录树基础：专辑归属、目录勾选、两套树入口；暴露 `MLD.tree` |
| `03a-dir-tags.js` | 目录快速改标签：取曲目、选封面、提交批量写标签 |
| `03a1-dir-tags-form.js` | 「快速修改标签」弹窗表单模板（纯模板） |
| `03b-dir-tree-build.js` | 目录树纯构建：从 `album_dir` 挂到音乐根、父子关系与子树计数；路径口径走 `MLD.tree` |
| `03b-dir-tree-norm.js` | 路径归一 `coreNormPath` 与大小写口径 `dirKey`；挂到 `MLD.tree` |
| `03b-dir-tree-render.js` | 目录树渲染：搜索命中标记、展开/折叠、选中态与空库提示 |
| `03c-dir-tree-bind.js` | 目录树事件绑定、目录内曲目取数 |
| `04a-selection.js` | 选中状态、局部回写、批量标记、专辑标记 |
| `04b-main-render.js` | `renderMain` 与菜单按钮 `menuBtn`；类目菜单通过 `MLD.main.renderMenu` 运行时取 |
| `04b1-category-counts.js` | 八个主类目与 `categoryCounts`（专辑/曲目两套口径）；挂到 `MLD.main` |
| `04b2-category-menu.js` | 类目菜单渲染与点击切换（全库/范围、专辑/曲目）；挂到 `MLD.main` |
| `04c-album-actions.js` | 专辑状态口径、勾选集合、批量修复问题码与下载曲目选择 |
| `04c-album-plan.js` | 专辑卡片按钮与多选「逐张处理」计划弹窗 |
| `04c1-fix-actions.js` | 批量修复：所选问题走本地修复，缺歌词/无时间轴顺手补下载 |
| `04d1-tool-actions.js` | 工具动作栏分发（按目录/曲目/专辑）与当前列表全选 |
| `04d1a-tool-views.js` | 工具动作栏三类视图的按钮文案（纯计算） |
| `04d2-album-badges.js` | 专辑问题标签、名称附注、匹配状态徽标 |
| `05-album-detail.js` | 专辑详情页渲染、手机端布局、打开专辑与确认框；动作计划走 `MLD.detail` |
| `05a-album-grid.js` | 专辑网格、视图内搜索、列表卡片事件 |
| `05a0-album-actions.js` | 详情页整张动作计划与 `data-act` 分派；挂到 `MLD.detail` |
| `05a1-album-pager.js` | 分页：页码计算、上下页按钮、翻页事件（网格与曲目清单共用） |
| `05b-track-card.js` | 曲目卡片模板与动作按钮渲染 |
| `05b1-track-action-plan.js` | 单曲动作计划：主/次/更多动作与按钮文案（纯计算） |
| `06a-actions-core.js` | 任务启动、标记、可修动作、dry-run 与查询任务；内嵌歌词两动作在 06a1 |
| `06a1-inline-lyrics.js` | 内嵌歌词：写入音频、导出为 .lrc，均走确认弹窗 |
| `06b-download-fix.js` | 专辑匹配判定、直播结果回填、下载入口与预览请求 |
| `06b0-download-row.js` | 下载预览行级组件：歌词逐行对比 HTML、候选动作标签与可勾选判断 |
| `06b1-download-preview.js` | 下载预览编排、曲目勾选联动与执行下载 |
| `06b1a-download-compare.js` | 预览两块 HTML：右侧逐行对比、左侧整张曲目勾选 |
| `06b2-download-fix-actions.js` | 批量下载、专辑/曲目修复、重命名音频 |
| `06b3-modal-jobs.js` | 弹窗 request 与后台查询任务绑定、关闭时取消 |
| `06c-actions-album.js` | 专辑匹配/核对、快速修复、批量修复 |
| `06d-actions-auto.js` | 确认建议版本、自动处理、标签预览与批量刮削 |
| `06e1-version-search.js` | 版本手动查询条：表单渲染与按钮/回车绑定 |
| `06e2-unmatch.js` | 取消专辑平台匹配：确认、提交与局部刷新 |
| `06e3-version-list.js` | 平台专辑候选列表模板：版本卡、差异提示、歌手其它专辑（纯计算） |
| `06e3-version-picker.js` | 版本候选查询任务、弹出模态与选版按钮绑定 |
| `06e4-version-pick.js` | 选版提交：禁用按钮、记录映射、刷新与下载预览衔接 |
| `07-modal.js` | 弹窗基础：显示/关闭、请求序号与当前弹窗判定；暴露 `MLD.ui.showModal` / `hideModal` / `isCurrentModalRequest` |
| `07a-candidates.js` | 歌词候选弹窗流程：检索任务、失败保留查询条、展开/纯音乐/写入的分派与绑定；暴露 `MLD.ui.openCandidates` |
| `07a1-candidate-cards.js` | 候选弹窗的手动查询条与候选卡片模板（来源、推荐、分数、原因、预览） |
| `07b-meta-editor.js` | 歌词预览、单曲/专辑标签编辑编排（行生成、保存、刷新）；封面块与交互走 `MLD.ui.metaCoverBlock` / `wireMetaCover` |
| `07b1-lyric-editor.js` | 歌词编辑器：乱码行跳转/替换、预检与保存、保存结果本地化；通过 `MLD.ui.openEditor` 调用 |
| `07b2-cover-picker.js` | 封面选择：本地图片校验、1200px JPEG 压缩与属性转义；挂到 `MLD.ui` |
| `07b3-meta-cover.js` | 单曲标签编辑的封面块：HTML 生成、选图/恢复绑定、`pendingCover` 读取器；挂到 `MLD.ui` |
| `07c-playback.js` | 试听与歌词联动、整体偏移调整；歌词行/工具条通过 `MLD.ui` 取 07c1 的 helper |
| `07c1-playback-lyric.js` | 歌词渲染：`lyricHtml`、偏移工具条、逐句行 HTML；挂到 `MLD.ui` |
| `07c2-audio-diagnose.js` | 音频加载失败诊断：Range 取后端错误 + `/api/diag/audio` 摊开权限；挂到 `MLD.ui` |
| `08-jobs.js` | 任务核心：时间/进度换算、跟随者轮询与分发、任务条关闭状态；暴露 `MLD.jobs` |
| `08-jobs2-scan-slot.js` | 扫描槽位：扫描/全自动按钮锁定、占槽任务类型与跨客户端 busy 探测 |
| `08a-job-detail.js` | 任务条：标题/阶段/进度/日志；通过 `MLD.jobs` 取核心 helper |
| `08a-job-result.js` | 任务结果汇总 HTML：统计行、明细表、读取失败目录与可疑空根折叠块（纯计算） |
| `08a1-job-modal.js` | 任务详情弹窗：元信息、结果/队列/日志与失败项重试 |
| `08a2-job-list.js` | 任务面板列表：排队/运行行渲染、取消按钮、一次性 `/api/jobs` 轮询 |
| `08b-job-watch.js` | 任务跟随者：收尾、启动跟随与取消 |
| `08b1-lib-refresh.js` | 任务收尾后的曲库刷新闸门：1.5 秒窗口内合并成一次尾部刷新 |
| `08b1a-job-watch-error.js` | 进度连续 5 次取不到时的错误终态收尾（构造失败结果、收尾提示、回调） |
| `09-settings.js` | 曲库刷新与 30 秒自动刷新基线；暴露 `MLD.settings.refreshData` 核心入口 |
| `09h-settings-drawer.js` | 设置抽屉辅助：字节格式化、操作记录、页签切换与只读目录候选（晚于 09g 加载） |
| `09h1-settings-open.js` | 打开设置抽屉：回填配置、Cookie/通知只写字段、地区表与首屏面板 |
| `09g-settings-panels.js` | 缓存面板：试听/封面统计与任务占用轮询；清理入口见 `09g4` |
| `09g4-settings-cache-clear.js` | 缓存清理入口：封面/试听缓存的确认弹窗、调用与结果提示 |
| `09g1-settings-autoscrape.js` | 自动刮削：状态读取、空闲轮询与手动触发 |
| `09g2-settings-notify.js` | 通知配置：表单取值、Webhook/邮箱预校验、分通道测试 |
| `09g3-settings-dirprobe.js` | 目录访问体检：轮询、失败清单与全库体检/取消入口 |
| `09a-tools.js` | 内置类别数据（四类与国家码）、整理表单回填 `fillOrgForm`；挂到 `MLD.tools` |
| `09a0-tools-categories.js` | 地区类别表读写：底稿行、配置合并、表↔配置 payload、属性转义；挂到 `MLD.tools` |
| `09a1-tool-pages.js` | 待整理工作台页面开合：页面标题/说明、视图切换与各页初始化分派 |
| `09a1a-tool-init.js` | 工具页初始化（整理/CUE）与按源目录分组的文件夹列表、筛选 |
| `09a2-drawer.js` | 设置抽屉开关：滚动锁定、关闭时停缓存与体检轮询 |
| `09a2-services.js` | 接口源健康与体检请求；初始化 `MLD.services` 命名空间 |
| `09a2c-services-cookie.js` | Cookie 保存状态回显（不回显明文）与两步确认清除 |
| `09a2d-services-cookie-check.js` | Cookie 登录态检测：状态标签、输入防抖与序号防旧响应 |
| `09a3-services-net.js` | 网络诊断（DNS/TCP/TLS/HTTP 分层）与歌手别名联网查询 |
| `09a4-cue.js` | CUE 扫描与列表渲染（整轨/一轨一文件两种形态） |
| `09a4a-cue-actions.js` | CUE 执行：补标签改名、整轨分割、`cue_target_exists` 后的续切 |
| `09a5-tools-table.js` | 地区类别表渲染：三列可编辑行、行内改值与删除 |
| `09b-organize.js` | 自动整理预览核心：表单快照、过期标记、预览请求与行内状态；暴露 `MLD.organize` 的预览入口 |
| `09b0-organize-ops.js` | 单首/整张入库执行：确认、逐行翻译状态、随行文件清理与结果回写 |
| `09b1-organize-run.js` | 开始整理与批次结果统计；通过 `MLD.organize` 调用单首/整张执行 |
| `09b2-organize-render.js` | 整理预览表格：专辑分组、逐行路径、判定与操作入口 |
| `09b3-organize-tags.js` | 待整理源文件整组批量改标签：公共字段 + 封面，一次写进整组 |
| `09b3a-org-tag-single.js` | 待整理源文件单行改标签：写源文件、保存后重新预览 |
| `09b4-organize-labels.js` | 判定徽标、顶部统计文案、专辑分组 key/label 与可入库判定；挂到 `MLD.organize` |
| `09c-intake.js` | 最近入库队列加载、分页、忽略与撤销；暴露 `MLD.intake` 核心入口 |
| `09c0-intake-model.js` | 最近入库纯数据 helper：条目查找、草稿脏判定、标题、专辑分组与侧边标签 |
| `09c1-intake-detail.js` | 最近入库右侧详情面板：路径、随行文件、专辑批量与逐条操作 |
| `09c1-intake-render.js` | 最近入库范围页签与左侧列表渲染（专辑分组、分页「加载更早」） |
| `09c2-intake-actions.js` | 最近入库动作：初始化、范围切换、保存新路径与移动后重扫 |
| `09c3-intake-tags.js` | 最近入库改标签：弹窗表单、只写有变化的非空字段、保存后重扫 |
| `09c4-intake-mark.js` | 最近入库确认：单条确认、补拉整张、整张确认与整张撤销 |
| `09d-regions.js` | 命名风格预设、模板回填与库内反推；暴露 `MLD.regions` 风格入口 |
| `09d0-regions-rules.js` | 分类规则文本解析与序列化（`目录 | 关键词 | 字形`），纯字符串、不读 DOM |
| `09d1-regions-view.js` | 地区识别结果：加载/渲染、手工归类、忘记与识别任务 |
| `09e-settings-save.js` | 设置保存：账号改动拦截、提交、回读提示、通知预校验与目录变化提示；暴露 `MLD.pages.settings.saveConfig` |
| `09e1-auto-modal.js` | 全自动整理弹窗：选项、已选专辑范围与启动任务；暴露 `MLD.pages.settings.openAutoModal` |
| `09e2-config-payload.js` | 设置表单到 `/api/config` 请求体的收集（含自动整理、分类与通知），不含提交 |
| `09f-about.js` | 版本检查、关于面板、运行时长；暴露 `MLD.about` |
| `10a-bind-menu.js` | 顶部“更多工具”菜单动作；暴露 `MLD.nav.bindMenuActions` |
| `10b1-events-main.js` | 主界面事件：统计卡、设置/外观入口、语言切换、侧栏与更多工具、抽屉与整理开关、类别表 |
| `10b1a-events-tools.js` | 工具页事件：CUE 扫描/分割、整理与识别、工具页 tab、文件夹分组、入库分页、地区表归类 |
| `10b2-events-settings.js` | 整理预览、设置与服务事件：标签编辑器、探测、Cookie、通知、密码、缓存、别名 |
| `10b3-events-jobs.js` | 任务、弹窗与全局事件：扫描、选择、任务详情、Esc、复制、模式切换 |
| `10b4-bind-events.js` | 事件绑定编排：按原顺序调用 main/settings/jobs 三个域 |
| `99-boot.js` | 启动编排：health 检查、初始化钩子、首屏数据加载 |

## 为什么这么拆

- **分段仍按 `CUTS` 顺序拼接**，不靠文件名字典序；`99-boot.js` 固定放最后。
- **页面入口/事件模块用 IIFE + `MLD` 暴露**：内部函数留在模块作用域，跨模块调用走
  `MLD.dom` / `MLD.net` / `MLD.pages` / `MLD.about` / `MLD.nav` / `MLD.events`。
- **业务模块已收进 IIFE**：`02/03/04/04d2/05/06/06e1/07/08/08a/08b/09/09a~09g3` 以及 `09c1/09c2` 的内部函数和私有变量不再挂到 `window`，外部只通过
  `MLD.library` / `MLD.tree` / `MLD.main` / `MLD.detail` / `MLD.actions` / `MLD.ui` / `MLD.jobs` /
  `MLD.settings` / `MLD.tools` / `MLD.services` / `MLD.organize` / `MLD.intake` / `MLD.regions` 调用。
- **文案层也收进 IIFE**：`00-i18n` 只暴露 `MLD.i18n`；各业务模块在 IIFE 顶部按需
  `const { tr, trApi } = MLD.i18n;`，登录页使用 `MLD.i18n.tr` / `MLD.i18n.setLang`。
- **跨模块共享状态收口到 `MLD.shared`**：刷新 Promise、歌曲库签名、弹窗请求序号、抽屉开关、
  缓存轮询定时器、分类目录行。
- **所有分段都已收进 IIFE**：包括 `00-i18n`、`00-state`、`01-core` 在内的 115 个分段都不再向
  `window` 添加函数或变量；唯一保留的全局是 `window.MLD` 命名空间本身。
- **基础层通过 `MLD` 暴露**：`00-state` 暴露 `MLD.state`（状态对象 `S`）与 `MLD.stateApi`
  （模式快照/还原/自检由 `00-state2-schema` 注册）；`01-core` 暴露 `MLD.dom`、`MLD.net`、`MLD.ui`
  与 `MLD.core`（`esc` / `api` / `toast` / `NOTICE` 等）。
- **模块内用本地别名**：每个 IIFE 顶部按需写 `const S = MLD.state;`、
  `const { $, $$ } = MLD.dom;`、`const { esc, api, toast } = MLD.core;`，不在模块内部反复写
  `MLD.core.esc`，也不新增全局。
- **ESLint 直接检查源码**：`web-src` 和生成的 `app.js` 都只把 `MLD` 当只读全局；
  `no-unused-vars` 已开启，未使用的别名和局部函数（下划线开头除外）会直接失败。

- **渐进迁移**：旧的跨模块裸调用已经清零；后续优化直接在现有 `MLD` 边界内重构，不一次性改成
  ES module，也不引入 bundler。
- **不引入构建依赖**：当前仍只用仓库已有的 python3；ES module 阶段再评估 esbuild。

## 改代码的流程

1. 只编辑 `web-src/NN-*.js`，不要再动 `web/native/` 或 `web/app.js`；
2. 跑 `python tools/build_web.py`（或 `make web`）重新生成 `web/native/` 与 `web/i18n.js`；
3. `python tools/build_web.py --check` 可随时校验产物与源码是否一致；
4. `python tools/check_web_globals.py` 会拦住没有 IIFE 包裹的新业务分段，也会拒绝除
   `window.MLD` 外的任何 `window.xxx = ...` 全局写入；当前没有任何免包裹文件；
5. `python tools/check_segment_deps.py` 检查跨段契约：引用了没导出的 `MLD.x.y`、
   或段首 `const { a } = MLD.x;` 解构到加载更晚的段，都会直接失败（这是拆段最常见的坑）；
   跨段依赖还必须写进 `web-src/deps.json`——新增依赖改了代码但没声明会失败，
   确认后跑 `python tools/check_segment_deps.py --write-manifest` 重新生成并提交；
   每段头部还有一份 `@export` / `@import` 声明，改完代码跑
   `python tools/check_segment_deps.py --apply-headers` 自动对齐（见下节）；
6. `python tools/check_segment_sideeffects.py` 检查启动顺序：分段加载时只允许定义函数/常量、
   挂命名空间、`MLD.init.register(fn)` 三件事；除 `99-boot.js` 外任何加载期执行都会失败
   （白名单在 `tools/boot_sideeffects_allow.txt`，只减不加）；
7. `npm run lint` 检查源码与产物，未使用的局部变量会直接报错；
8. `tools/build_fpk.py --build` 打包前会自动 `--check`，不一致直接报错，不会打出旧前端。

## 切点规则

切点必须是**顶层函数定义**（`function xxx(` 或 `async function xxx(`，允许前导空格）。
`tools/split_web.py` 里的 `CUTS` 就是这份切点表，重新切分需要 `--force`。
注意：`CUTS` 现在是唯一真相，但它的「切段」能力依赖一份 `web/app.js` 作输入，
而拼接形态已经退场、仓库里没有这个文件了——真需要重切时先用
`python tools/build_web.py --classic` 生成临时 `web/app.js`，切完再删掉。

`09-settings.js` 与 `09a`、`09a2`、`09b`/`09b0`/`09b1`/`09b2`/`09b3`、`09c`~`09g3` 是从同一个巨石文件按**连续区间**切开的，切点用
`@line:` 段落标题定位（`/* ---------------- 地区类别表 ----------------` 等）。
这类纯搬家的切分必须保持原有顺序，拼回去的 `app.js` 由 `build_web.py --check` 校验。

新增功能时：优先加到语义匹配的那一段；只有确实开了新领域才新增 `NN-*.js`，
并同步更新 `CUTS`（否则重新切分会丢掉新文件里的内容）。

## 分段头部的 import/export 声明

每个分段开头（各自 IIFE 之前）有一块只给工具看的注释：

```js
/*
 * @export jobs: jobResultHtml
 * @import core: API_BASE, esc
 * @import i18n: tr, trAction, trApiItem
 */
```

- 内容由代码实测得出，不是手写愿望：`--apply-headers` 扫描 `MLD.x.y` 引用和
  `Object.assign(MLD.x, {...})` 导出后重写整块，116 段都有，随手跑一次就对齐；
- 门禁双向校验：`@export` 写了代码没导出、代码导出没写、`@import` 写了没用、代码用了没写，
  四种都直接失败；`--print-header 某段.js` 可以只打印某段应有的声明，用来核对；
- 只有引用、没有导出的分段合法（如 `10b4-bind-events`、`99-boot`），等价于纯副作用 import；
- 这些行**不进产物**：`build_web.py` 拼接时会把 `@import` / `@export` 行以及只剩声明的空注释块剥掉，
  `app.js` 不会因此变大（当前 387,036 字节，主要增量来自 ESM 段自动生成的
  `MLD.x = MLD.x || {}` 包装行，函数体本身逐字节不变）。
- 它的用处就是第 3 条前提的草稿：切 ES module 时把 `@import core: esc, API_BASE` 换成
  `import { esc, API_BASE } from "./01-core.js"`、`@export` 换成 `export` 即可，不必再重新分析一遍。

## 什么时候切 ES module

现在 116 段全部 IIFE，已经把“全局函数堆”收成单一 `MLD` 边界，第 1、2 条前提都已变成
可检查的机械规则（`check_segment_deps.py` 管依赖与每段头部声明，`check_segment_sideeffects.py` 管启动顺序）。
剩下两条满足后就可以开始切：

1. **每个分段能列出明确依赖**：跨段依赖已落成 `web-src/deps.json`（使用方 -> 定义方 -> 成员，
   当前 621 条，门禁强制“用了必须声明、声明必须用”），并且 116 段每段头部都有 `@import` / `@export`
   声明（由 `--apply-headers` 生成、门禁双向校验）；切模块时把每条改写成
   `import { loadLibrary } from "./02-library.js"` 并人工确认环路即可。
   `MLD.shared` 是纯数据体（可变状态字段），不参与 import/export 判定：写字段不算导出，
   否则同一份状态会在多个分段之间凭空长出互相依赖的边。
2. **`99-boot.js` 是唯一启动入口**：已由 `check_segment_sideeffects.py` 锁住——除 `99-boot.js`
   的 `boot()` 外，任何分段在加载时只能定义、挂命名空间或 `MLD.init.register(fn)`，
   业务初始化（含事件绑定、`?statecheck=1` 诊断）全部走钩子，与拼接顺序无关。
3. **构建与部署能直接服务多文件**：已落地最小形态——源码可以按 ES module 写（文件名带
   `.esm.js`，内部真 `import` / `export`），`build_web.py` 的 `wrap_esm()` 在拼接时把它们包回
   IIFE 并挂到命名空间，产物仍是单文件 `app.js`，浏览器加载方式不变、FPK 流程不变。
   命名空间不再靠文件名猜：`tools/segment_ns.py` 读每段头部的首个 `@export` 反查
   `./01-core.js` 对应 `core`，所以 `import { esc } from "./01-core.js"` 一定落到实际拥有者。
   首个试点是 `08a-job-result.esm.js`（纯计算模板，无 DOM）。
   将来要不要真的用 `type="module"` 加载多文件，等四个前提都齐了再决定。
4. **测试覆盖模块边界**：已补一层模块级 smoke（`tests/e2e/modules.mjs`，4 条）——它读
   每个 `.esm.js` 头部的 `@export`，逐条断言成员真的挂在 `MLD.<ns>` 上、且没有泄漏成全局；
   再对两个纯计算段做行为断言（分类规则的解析/序列化往返、候选模板的推荐位与数据出/缺提示）。
   环的变化另有机械门禁 `--cycles-check`（基线 `tools/cycles_baseline.txt`）：新段进环、
   或已有环变大直接失败，拆掉环只提示「可以收缩基线」。两者都进了 `npm run check:web` /
   `npm run test:e2e`。

建议路径：先选低耦合、**且不在依赖环里**的分段试点。`python tools/check_segment_deps.py --cycles`
会列出当前的结构：**116 段全部无环**（0 组）。

这里的情况已经变了：原先那个 63 段的大环（渲染 ↔ 动作 ↔ 任务条）已经拆干净，靠的不是搬运纯函数，
而是**命令反转**——`01-core` 里放一张命令表 `MLD.cmd`（`on(name, fn)` / `run(name, ...args)`，
表本身私有、不进 `deps.json`）。生产者在自己段里登记 `MLD.cmd.on("jobs.watch", watchJob)`，
消费者改写成 `MLD.cmd.run("jobs.watch", ...)`，于是「A 调 B 的回调」这条边在静态依赖里消失，
运行时行为不变：未登记返回 `undefined`（保住原来 `typeof x === "function"` 的防御语义），
已登记原样返回 handler 的返回值，`await` / `.then` / `return` 语义都不动。
现在共 **36 条命令**，覆盖渲染入口、任务轮询、播放、确认弹窗、入库详情、工具页初始化这些
「必须反向调用」的位置。环的下降轨迹：63 -> 57 -> 53 -> 43 -> 11 -> 7 -> 5 -> 4 -> 3 -> 0 组。

拆环时踩到的三个必须记住的点：

1. **解构别名绕过所有点号替换**。`const { liveWatchers, pollJobs } = MLD.jobs;` 之后代码里写的是
   裸名 `liveWatchers()`，只替换 `MLD.jobs.liveWatchers(` 会漏掉它。批量脚本要按「点号全名 +
   解构本地别名」双通道替换，并从 `const {...}` 里把成员摘掉。
2. **依赖门禁连注释里的完整点号调用都算引用**。注释里别写 `MLD.library.renderTrackResults()`。
3. **`to_esm.py` 的换行锚点按 `\n` 写**，文件是 CRLF 时 `(function (MLD) {\n` 匹配不上，
   IIFE 外壳不会被剥掉，产物里就会出现嵌套 `import`（lint 直接解析失败）。`web-src` 现在统一 LF。

设置区那两个环（4 段的抽屉环、3 段的 `pages.settings` 环）更早就拆掉了：`shared.drawerOpen` /
`shared.cacheBusyTimer` 归为数据体不算依赖，`fmtBytes` 从设置抽屉下沉到 `MLD.core`，
二级命名空间 `MLD.pages.settings` 不再被当成成员。

### 试点段的写法与门禁

`08a-job-result.esm.js` 是最早的试点，现在 **115 个段**都已按这个写法落地（占 116 段的 99%），
唯一没迁的是 `00-i18n.js`（它单独产出 `i18n.js`，是文案 key 表，转 ESM 没有收益）。
中途转过：主题、目录树构建、候选卡片、封面选择、下载对比、批量修复、
服务/COOKIE/网络探测、整理标签、地区、设置面板族、关于面板、菜单与工具事件、设置页三件套、
`events` 下的三个 bind 段、状态层根 `00-state` 与 `00-state2-schema`、模态框 `07-modal`、
启动入口 `99-boot`、依赖根 `01-core`（core / dom / net / ui 四个命名空间同段导出），
以及拆环后的 02/03/04/05/06/07/08/09 八个业务族（库加载、专辑详情、下载修复、版本选择、
播放、任务、工具页、入库、设置）。

转换不用手写：`python tools/to_esm.py <分段名>` 会按头部 `@import` / `@export` 机械搬家
（解构 → `import`、顶层定义加 `export`、删掉段尾 `Object.assign` / `MLD.x.y = y` / `MLD.x = { a, b }`、去掉 IIFE 外层），
并同步改 `split_web.py` 的 `CUTS`；`--check` 只打印计划。**一个文件可以导出多个命名空间**
（`01-core` 同时导出 `core` / `dom` / `net` / `ui`），头部写多行 `@export` 即可，构建时按命名空间
各生成一条 `Object.assign`；转换器还会把其它 ESM 段里指向本段旧文件名的 `import` 说明符一起改掉。
**公共名可以不同于本地名**：头部写 `@export events: main=bindMainEvents`，
转换器会保留本地函数私有、在段尾补 `export { bindMainEvents as main };`，
构建时生成 `Object.assign(MLD.events, { main: bindMainEvents })`。
这样「对外叫 main、内部叫 bindMainEvents」的老段不用改函数名就能迁；别名必须能在文件里
找到对应的 `MLD.events.main = bindMainEvents;` 挂载行，转换器据此确认对应关系。
**一个 `const { a, b } = MLD.<ns>;` 拆出来的成员可能属于不同分段**（同一命名空间由多段共同导出），
转换器按 `(文件, 成员)` 逐个反查 owning 文件再生成 import，不能按命名空间猜文件。

**转换前的硬性可行性检查**（`to_esm.validate()`，`convert()` 会先跑一遍）：

- **`let` / `var` 的共享状态不能当 ESM 绑定**。构建把 `import` 包成加载期 `const { x } = MLD.<ns>;`，
  是一次快照；被多处重写的状态变量搬过去就会读到过期值，或在模块内写只改变量不写属性。
  所以 `@export` 成员必须是 `function` / `class` / `const`，`import` 的目标段也必须真的 `@export` 它、
  且同样是不可变绑定。注意 `04c1-fix-actions` 的 `selectedTrackIds` 是**函数**不是状态，所以能转；
  真正挡住的是把 `MLD.<ns>` 里的可变状态当绑定用的段。
  **例外**：`let` 但全库只有声明那一次赋值（典型 `let NOTICE = { msg: "" }`，之后只改字段）——
  绑定身份不变，快照拿到的就是同一个对象，`to_esm.validate()` 的 `stable_binding()` 会放行。
- **二级命名空间的段已能转**：`@export pages.settings: saveConfig` 这种点号命名空间，
  源文件里的挂载行 `MLD.pages.settings.saveConfig = saveConfig` 会被转成
  `export function saveConfig` + 构建期 `Object.assign(MLD.pages.settings, {...})`。
- **加载期真的要执行逻辑的段用 `@sideeffect` 放行**：`00-state`（建 `MLD.state` / `pages` / `shared` 容器）、
  `00-state2-schema`（把自检登记成钩子）、`10b4-bind-events`（登记事件绑定）、`99-boot`（唯一启动入口）。
  文件名写死在 `tools/segment_ns.py` 的 `SIDE_EFFECT_SEGMENTS`，光在头部写 `@sideeffect`
  但不在名单里会被门禁拦下——避免这个标记变成随手可加的逃逸口。
  名单内的段照样不许写非 `MLD` 全局（`check_web_globals.py` 的 `window.X =` 检查不放过），
  也不许新增加载期执行语句（`tools/boot_sideeffects_allow.txt` 只减不加）。
- **`MLD.cmd.on(...)` 允许留在 ESM 段顶层**：它只往命令私有表写一条，不碰 DOM / 状态，和启动门禁
  「加载期只允许定义与登记」同口径，所以 `check_web_globals.py` 的 ESM 顶层语句检查单独放行它。
  转档后每个段的 `@import cmd:` 必须按实际用到的 `on` / `run` 生成，写多了或写少了都会被拦。
- **转档改名会牵动两个基线**：`deps.json` 要用 `--write-manifest` 重生成（键是文件名）；
  `tools/i18n_baseline.json` 的键要从 `X.js` 迁到 `X.esm.js`，否则该段已有的中文会被当成
  「新文件裸中文」直接失败。迁移只搬计数、不放宽基线。
- `00-i18n.js` 单独产出 `i18n.js`，不进 `app.js`，永远不参与 ESM 迁移。
- `00-state` 这类「容器根」段允许在顶层写 `MLD.state = S;` / `MLD.x = MLD.x || {}`，
  这属于「把自己挂到命名空间」，不算副作用（`SAFE_PREFIX`，IIFE 段与 ESM 段同规则）。


```js
/* @export jobs: jobResultHtml
 * @import core: API_BASE, esc
 * @import i18n: tr, trAction, trApiItem, trFixDetails, trJobResult, trServer
 */
import { API_BASE, esc } from "./01-core.js";
import { tr, trAction, trApiItem, trFixDetails, trJobResult, trServer } from "./00-i18n.js";

export function jobResultHtml(j, finished) { ... }
```

- 头部 `@export` / `@import` 仍然必须写：它是依赖门禁、`segment_ns` 反查命名空间、构建挂载的共同输入；
  `import` 行必须和头部的 `@import` 一致，否则 `check_segment_deps.py` 双向校验失败。
- 顶层只允许 `import` 声明和 `export function`：`check_web_globals.py` 对 `.esm.js` 改判这一条
  （不再要求 IIFE），`check_segment_sideeffects.py` 对 `export const/let/var` 的初始化表达式
  仍按加载期执行列为副作用。
- `eslint.config.mjs` 给 `*.esm.js` 单独一组 `sourceType: "module"`，其余分段仍是 `script`。
- 产物侧不用手写 `Object.assign`：构建时自动生成命名空间链和 `Object.assign(MLD.<ns>, {...})`，
  生成结果与手写 IIFE 完全等价（`app.js` 的 diff 只有导入解构顺序与注释位置）。

## 原生 ES module 形态（唯一形态）

**默认页面加载的就是原生 ES module，发布包里也只有这一套**：

```
python tools/build_web.py            # 产出 cmd/musiclibdoc/web/native/ + web/i18n.js
python tools/build_web.py --classic   # 额外生成拼接形态，仅本地对照
```

| 形态 | 入口 | 用途 |
|---|---|---|
| 原生 ES module | `web/index.html` → `native/app.mjs` | 唯一形态，线上真正加载、进 `go:embed` |
| 拼接产物 | 本地 `web/classic.html` → `app.js` | 仅 `--classic` 生成，用于本地对照，不进二进制与版本库 |

- `web/native/00-mld.js` 定义 `globalThis.MLD` 并 `export { MLD }`，其余每段一个同名模块；
  模块头注入 `import { MLD } from "./00-mld.js"`、`import "./00-state.esm.js"`（`state`/`pages`/`shared`
  是纯数据容器，不算依赖，必须显式补这一行）以及 `deps.json` 里所有 provider。
- 加载顺序由 import 图决定，不再由 `CUTS` 决定；`native/app.mjs` 只是按拓扑序 barrel import，
  保证和拼接形态的初始化次序一致。
- 原生形态没有 IIFE 外壳，所以挂命名空间得自己补：`ns_attach_lines()` 被拼接形态和原生形态共用，
  每段尾部追加 `MLD.<ns> = MLD.<ns> || {}` + `Object.assign(MLD.<ns>, {...})`。
  第一次跑就暴露了漏挂的后果：`MLD.init.register` 全是 `undefined`。
- `00-i18n.js` 不是模块，`import { tr } from "./00-i18n.js"` 会改写成 `const { tr } = MLD.i18n;`，
  靠 `00-i18n.js` 作为普通脚本先加载（普通脚本先于 deferred module 执行，顺序天然正确）。
- `classic.html` 由 `index.html` 反向替换生成：把 `type="module" src="native/app.mjs"` 换回
  `<script src="app.js"></script>`，并打上 `mld-classic` meta。它不再手写，改页面只改 `index.html`。
- `embed.go` 是 `//go:embed web/* web/native/* ui/*`，`FileServer` 能直接取到 `web/native/`；
  `server.go` 对 `/` 注入版本号时**两个入口都破缓存**（`native/app.mjs?v=` 与 `app.js?v=`），
  并把 `.mjs` 加进 `no-cache` 后缀表（否则模块入口会被浏览器缓存住，升级后仍跑旧代码）。
- `npm run check:web` 里的构建检查已带 `--native`，产物漂移会直接失败；`npm run build:web` 一键重生成。
- `tests/e2e/native.mjs` 打开 `/`（原生形态），`tests/e2e/classic.mjs` 打开 `/classic.html`，
  两条都复用 `tests/e2e/ns-check.mjs` 的 `assertNamespaces()` —— 同一份命名空间清单在两种形态上各跑一遍，
  这样「115 个模块的命名空间挂载与拼接形态一致」有实测证据，而不是靠肉眼看。

## 拼接顺序由依赖图决定

`app.js` 里 115 段的拼接顺序**不再是文件名的历史物理顺序**，而是
`tools/segment_order.py` 对 `deps.json` 做拓扑排序（Kahn + SCC 缩点）算出来的加载序：

- 固定最先：`00-i18n.js`（独立文件）、`00-state.esm.js`、`00-state2-schema.esm.js`——数据体与字段登记，别段加载期就要读；
- 固定最后：`99-boot.esm.js`——唯一启动入口；
- 中间 112 段：provider 一定排在消费者之前；同层按 baseline（`split_web.py` 的 `CUTS`）索引小的先出，尽量少动；
- 出现环直接报错并打印组分，不猜；`check_segment_deps.py` 的「加载更晚」判定也改用同一个顺序函数，两边不会各算一套。

为什么必须这么改：历史顺序是拆分原始巨文件时的物理顺序，跟依赖方向不一致（UI 段在前、
动作段在后）。产物里 `import { esc } from "./01-core.esm.js"` 会变成 IIFE 顶部的
`const { esc } = MLD.core;`，那是**加载期**解构，provider 没先跑就是 `undefined`。
按依赖排序后，「provider 更晚」这一类引用从根上消失，跨段契约可以统一成 `import`。

## 跨段契约：`import` 还是 `MLD.<ns>.<member>`

两种写法在源码里都合法，但**不是随便挑**：

| 写法 | 产物里变成 | 适用 |
|---|---|---|
| `import { esc } from "./01-core.esm.js"` | IIFE 顶部的 `const { esc } = MLD.core;`（**加载期**解构） | 默认写法（顺序已由依赖图保证 provider 在前） |
| `MLD.core.esc(...)` | 调用时才读属性 | 需要延迟绑定：命令表 `MLD.cmd.run`、启动注册表 `MLD.init.register`、数据体 `MLD.shared` / `MLD.state` |

`check_segment_deps.py` 两头都管：`import` 了更晚的段会直接报
「该段加载更晚 → 改成 MLD 点号访问」；这条以前只查 IIFE 段的加载期解构，ESM 段是漏洞，
迁过一次就踩到了 —— `const $ = MLD.dom.$;` 被改成 `const $ = $;`（自引用 TDZ），
`saveConfig` 里 `configSaveBody()` 一调就抛 `Cannot access '$' before initialization`。

迁移用的硬约束（脚本化执行时逐条校验）：
1. 成员在 provider 上的命名空间归属必须就是被引用的 ns —— `api` 这类别名不动，
   否则 import 行会落到另一个命名空间，头部 `@import` 与实际引用对不上；
2. provider 必须排在本段之前（由 `segment_order.load_order` 判定，不再看文件名先后）；
3. 消费方头部已经 `@import` 了这个成员（改完不新增依赖边、不会造环）；
4. 本文件里裸名一次都不能出现过（形参、局部别名 `const $ = MLD.dom.$`、对象键都算）——
   判断要用 lookaround 而不是 `\b`：`$` 不是单词字符，`\b$` 永远匹配不上。
