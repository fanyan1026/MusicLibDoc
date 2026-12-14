/* 原生 ES module 构建产物（源：web-src/00-state.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";

/* 
 * @export init: hooks, register, run
 * @sideeffect 本段是状态层根：加载时就建好 MLD.state / pages / shared 容器
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 乐库医生 MusicLibDoc —— 状态层
 *
 * 全局状态 S 的字段登记、专辑/目录两种浏览模式的快照与还原、统一写入口。
 * 状态对象本身只在本 IIFE 内声明，通过 `MLD.state` 暴露；各业务模块在顶部用
 * `const S = MLD.state;` 取到同一个对象引用，因此读写语义与拆分前一致。
 *
 * 为什么要有字段登记（STATE_SCHEMA）：
 *   1. 「切模式快照哪些字段、默认值是什么」只保留一份真相，避免
 *      MODE_STATE_KEYS 与 defaultsForMode 两处手写清单各自漂移（之前就出过漏字段）；
 *   2. 新增字段忘了登记时，?statecheck=1 能直接抓出来；
 *   3. dumpState() 给出可读快照，排查「切 tab 串台」不用再靠猜。
 */

const S = {
  // ---- 服务端数据 ----
  config: { music_dirs: [], providers: {}, min_match_score: 65 },
  lib: { artists: [], albums: [], orphan_count: 0 },
  tracks: {},
  tracksReady: false,      // 曲目全量是否已按需加载（首屏只拉专辑骨架）
  tracksError: "",         // 上一次拉 /api/tracks 的错误，供占位/重试按钮用
  libVersion: 0,           // 每次重建骨架 +1，供曲目筛选的 albumOf 缓存失效判断
  tracksVersion: 0,        // 每次重拉 /api/tracks +1，供目录树缓存失效判断
  stats: {},
  viewer: false,           // 飞牛网关普通用户：只读访客，隐藏写操作
  // ---- 任务跟随 ----
  jobId: null,
  jobKind: "",
  job: null,
  jobDetailOpen: false,
  pollTimer: null,
  jobWatchers: [],   // 支持多个任务同时被跟随，避免后来提交的任务把前一个弹窗的回调顶掉
  scanBusyRemote: false, // 后端全局扫描槽位占用（别的浏览器/设备启动的扫描、下载）
  // ---- 播放 ----
  player: null,
  // ---- 待整理工作台 ----
  toolPage: null,          // null | organize | cue | intake：左侧待整理下的独立页面
  toolFolders: { organize: "", cue: "" }, // 两个工具各自记住选中的子目录，互不干扰
  orgPreviewData: null,    // 最近一次预览整理结果：左侧目录树与文件夹过滤都基于它
  orgPreviewStale: false,  // 目录内容在预览后发生变化（自动入库/整理/扫描），下次进入需重算
  cueData: null,           // 最近一次 CUE 扫描结果
  intakeScope: "pending",  // 最近入库工作台：pending 待确认 | confirmed 已确认
  intakeConfirmedCount: 0, // 已确认记录数（侧栏/页签用）
  intakeOffset: 0,        // 当前分页已加载到第几条
  intakeHasMore: false,   // 是否还有更早的记录可加载
  intakeTotal: 0,         // 当前视图的总条数（分页提示用）
  // ---- 界面偏好 ----
  sideTab: "album",          // album | dir，两种互不干扰的浏览模式
  // 每种模式各自保存一套完整状态：切换时 saveMode 快照、restoreMode 还原，互不干扰。
  // 之前所有模式共用 S 顶层字段、切 tab 硬重置一堆字段，导致串台（切回专辑还是曲目视图）。
  modes: {
    album: null,             // 首次进入时用 defaultsForMode 初始化
    dir: null,
  },
  // ---- 浏览模式（每模式一份）----
  view: "albums",          // albums | detail | tracks | dirtracks
  dirFilter: "",             // 目录视图选中的目录路径，主视图只列这个目录（含子目录）的曲目
  currentAlbum: null,
  filter: "all",           // all / none / review / matched / missing / bad / warn
  artistFilter: "",        // 左树点「专辑艺术家」后，主视图只列该艺术家的专辑
  lastScopeArtist: "",     // 最近一次选中的艺术家；仅内部记忆，不再用于残留「范围」行
  statKind: null,
  statPage: 1,
  gridPage: 1,             // 专辑卡片分页：一页 24 张，避免几千张专辑拖垮页面
  search: "",
  treeSearch: "",
  dirSearch: "",          // 目录模式右侧搜索框：只过滤右侧曲目列表，与专辑模式 S.search 互不影响
  selTracks: new Set(),
  selAlbums: new Set(),
  selArtists: new Set(),
  openArtists: new Set(),
  dirCollapsed: new Set(),   // 目录视图里「用户手动折叠」的节点；默认全展开，扫描出新节点也展开
  // ---- 内部 ----
  rev: 0,                    // setState 的写入计数，仅用于调试追踪
};

/* ---------------- 前端模块命名空间 ----------------
 * 分段按 tools/split_web.py 的 CUTS 顺序拼成一个 app.js，但每块通过
 * window.MLD 暴露明确入口，内部函数留在各自的 IIFE 里，不再往全局堆符号。
 */
MLD.state = S;
MLD.pages = MLD.pages || {};
MLD.shared = MLD.shared || { refreshPromise: null, libStatsSig: null, modalRequestSeq: 0, catDirRows: [], cacheBusyTimer: null, drawerOpen: false };

/* 初始化钩子：只登记，真正执行交给 99-boot 的 run()。 */
export const hooks = [];
export function register(fn) {
  if (typeof fn === "function") hooks.push(fn);
}
export async function run() {
  for (const fn of hooks) await fn();
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.init = MLD.init || {};
Object.assign(MLD.init, { hooks, register, run });
