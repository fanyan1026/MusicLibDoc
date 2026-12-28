/**
 * 应用外壳：顶栏 + 左栏九项 + 左侧列表 + 内容区。
 *
 * 布局的所有权都在这里：哪个入口算选中、左侧列表显示哪个、内容区渲染哪个页面，
 * 全部由路由决定（HashRouter），页面组件不参与「显示/隐藏谁」的判断。
 */
import { cloneElement, isValidElement, lazy, Suspense, useEffect, useMemo, useRef, useState, type ReactElement, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { NavLink, Route, Routes, useLocation, useNavigate, useOutlet, useSearchParams } from "react-router-dom";
import { JobBar, Toasts } from "./components";
import { post } from "./api/client";
import { useLibrary, buildDirTree } from "./stores/library";
import { useAuth, useCanWrite } from "./stores/auth";
import { useStatus, isScanJob, jobPercent } from "./stores/status";
import { useTools, pendingFolders } from "./stores/tools";
import { useUi, type Theme } from "./stores/ui";
// 页面按路由懒加载：首包只带外壳与当前页，其余页面访问时再拉对应 chunk。
const AlbumsView = lazy(() => import("./views/AlbumsView"));
const DirsView = lazy(() => import("./views/DirsView"));
const PendingView = lazy(() => import("./views/PendingView"));
const CueView = lazy(() => import("./views/CueView"));
const IntakeView = lazy(() => import("./views/IntakeView"));
const StatsView = lazy(() => import("./views/StatsView"));
const LosslessView = lazy(() => import("./views/LosslessView"));
const JobsView = lazy(() => import("./views/JobsView"));
const SettingsView = lazy(() => import("./views/SettingsView"));
import { t, trJobMessage, trText, type MessageKey } from "./i18n";
import { placeAnchoredMenu } from "./ui/anchoredMenu";

type NavItem = { to: string; label: MessageKey; icon: JSX.Element; list?: boolean };

/** 手机底部导航每项只有半屏六分之一宽：英文全称太长会互相压字，底栏用短标签，侧栏仍用全称。 */
const MOBILE_SHORT_EN: Record<string, string> = {
  "/dirs": "Library",
  "/pending": "Pending",
};

/** CUE 路径统一成 `/` 分隔后取所在目录（不含文件名）。 */
function cueDirOf(p: unknown): string {
  return String(p || "").replace(/\\/g, "/").split("/").slice(0, -1).join("/");
}

/** 判断某条 CUE 是否位于目录 d 下，按路径边界匹配，避免 /a/b 命中 /a/bc。 */
function cueInDir(cue: unknown, dir: string): boolean {
  const cd = cueDirOf(cue);
  if (!dir) return cd === "";
  return cd === dir || cd.startsWith(dir + "/");
}

const NAV: NavItem[] = [
  {
    to: "/albums",
    label: "ui.albums.albums_2",
    list: true,
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <rect x="3" y="4" width="8" height="16" rx="1.5" />
        <rect x="13" y="4" width="8" height="16" rx="1.5" />
        <path d="M5.5 9h3M5.5 12h3M15.5 9h3M15.5 12h3" />
      </svg>
    ),
  },
  {
    to: "/dirs",
    label: "ui.app.library_dirs",
    list: true,
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
      </svg>
    ),
  },
  {
    to: "/pending",
    label: "ui.common.pending_files",
    list: true,
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M4 7h16M4 12h10M4 17h7" />
        <path d="M17 13l3 3 3-3" transform="translate(-2 0)" />
      </svg>
    ),
  },
  {
    to: "/cue",
    label: "ui.cue.cue_split",
    list: true,
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M4 6h16M4 12h16M4 18h16" />
        <path d="M9 3v18M15 3v18" strokeDasharray="2 3" />
      </svg>
    ),
  },
  {
    to: "/intake",
    label: "ui.intake.recently_added",
    list: true,
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M12 4v10m0 0l-3.5-3.5M12 14l3.5-3.5" />
        <path d="M4 16v3a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-3" />
      </svg>
    ),
  },
  {
    to: "/stats",
    label: "ui.common.library_stats",
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M4 20V9M10 20V4M16 20v-7M20 20V7" />
      </svg>
    ),
  },
  {
    to: "/lossless",
    label: "ui.common.lossless_check",
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M3 12h2.5l2-5 3 10 2.5-7 2 4H21" />
      </svg>
    ),
  },
  {
    to: "/jobs",
    label: "ui.jobs.jobs",
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <path d="M4.5 7h15M4.5 12h15M4.5 17h9" />
      </svg>
    ),
  },
  {
    to: "/settings",
    label: "ui.common.settings",
    icon: (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
        <circle cx="12" cy="12" r="3.2" />
        <path d="M12 3v3M12 18v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M3 12h3M18 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1" />
      </svg>
    ),
  },
];

/** 左栏列表上方的小工具条：筛选框 + 排序切换。 */
function RailTools({ q, setQ, sort, toggleSort, placeholder }: { q: string; setQ: (v: string) => void; sort?: "count" | "name"; toggleSort?: () => void; placeholder: MessageKey }) {
  return (
    <div className="rail-tools">
      <input className="rail-search" type="search" value={q} placeholder={t(placeholder)} aria-label={t(placeholder)} onChange={(e) => setQ(e.target.value)} />
      {sort && toggleSort ? (
        <button className="rail-sort" onClick={toggleSort} title={t("ui.app.toggle_between_by_by")}>
          {t(sort === "count" ? "ui.app.by_2" : "ui.app.by")}
        </button>
      ) : null}
    </div>
  );
}

/** 大库左栏先渲染前 N 项，其余点「显示全部」再展开，避免首屏生成上万个 DOM 节点。 */
const RAIL_ROW_LIMIT = 200;

/** 左侧列表：按当前路由决定显示什么，列表吃掉栏内剩余高度，超出滚动。 */
function RailList() {
  const { pathname } = useLocation();
  const [params, setParams] = useSearchParams();
  const albums = useLibrary((s) => s.albums);
  const artists = useLibrary((s) => s.artists) || [];
  const cfg = useLibrary((s) => s.config);
  const lang = useUi((s) => s.lang);
  const tools = useTools();
  const [q, setQ] = useState("");
  const [sort, setSort] = useState<"count" | "name">("count");
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(new Set());
  const needle = q.trim().toLowerCase();
  // 展开状态绑定当前路径/筛选/排序；条件一变就同步回到前 200 项，避免旧的大上限
  // 在新关键词第一次渲染时先把整份匹配结果塞进 DOM，再等 effect 收回。
  const filterKey = `${pathname}\u0000${needle}\u0000${sort}`;
  const [artistLimit, setArtistLimit] = useState({ key: filterKey, n: RAIL_ROW_LIMIT });
  const [dirLimit, setDirLimit] = useState({ key: filterKey, n: RAIL_ROW_LIMIT });
  const artistShownLimit = artistLimit.key === filterKey ? artistLimit.n : RAIL_ROW_LIMIT;
  const dirShownLimit = dirLimit.key === filterKey ? dirLimit.n : RAIL_ROW_LIMIT;
  const hit = (s: string) => !needle || s.toLowerCase().includes(needle);

  const artistRows = useMemo(
    () =>
      artists.length
        ? artists.map((a) => ({ id: a.id, name: a.name || a.id, n: a.album_count || 0 }))
        : Array.from(
            albums.reduce((m, al) => m.set(al.artist_id, { id: al.artist_id, name: al.artist || t("ui.album.unknown_artist"), n: (m.get(al.artist_id)?.n || 0) + 1 }), new Map<string, { id: string; name: string; n: number }>()),
          ).map(([, v]) => v),
    // lang 必须参与依赖：t() 读取当前语言，切换语言后兜底艺人名要随之重新渲染。
    [albums, artists, lang],
  );
  const artistMatches = useMemo(
    () =>
      artistRows
        .filter((r) => !needle || r.name.toLowerCase().includes(needle))
        .sort((a, b) => (sort === "count" ? b.n - a.n || a.name.localeCompare(b.name, "zh-CN") : a.name.localeCompare(b.name, "zh-CN"))),
    [artistRows, needle, sort],
  );
  const dirTree = useMemo(() => buildDirTree(albums, cfg?.music_dirs || []), [albums, cfg?.music_dirs]);
  const dirFlat = useMemo(() => {
    if (pathname !== "/dirs") return [];
    const flat: Array<{ path: string; name: string; depth: number; count: number; kids: number }> = [];
    const walk = (nodes: ReturnType<typeof buildDirTree>, depth: number, forceOpen = false) => {
      nodes.forEach((n) => {
        flat.push({ path: n.path, name: n.name, depth, count: n.albumCount, kids: n.children.length });
        if (forceOpen || !collapsedDirs.has(n.path)) walk(n.children, depth + 1, forceOpen);
      });
    };
    // 搜索时自动展开所有层级，避免命中的子目录被折叠状态藏起来。
    walk(dirTree, 0, !!needle);
    return flat.filter((n) => !needle || n.path.toLowerCase().includes(needle));
  }, [pathname, dirTree, collapsedDirs, needle]);

  const toggleDir = (path: string) => {
    setCollapsedDirs((prev) => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  useEffect(() => {
    setQ("");
  }, [pathname]);

  useEffect(() => {
    if (pathname === "/pending" && !tools.pending && !tools.pendingLoading) void tools.loadPending();
    if (pathname === "/cue" && !tools.cueItems.length && !tools.cueLoading) void tools.loadCue();
    if (pathname === "/intake" && !tools.intake && !tools.intakeLoading) void tools.loadIntake();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname]);

  if (pathname === "/albums") {
    const current = params.get("artist") || "";
    const rows = artistRows;
    const matched = artistMatches;
    const shown = matched.slice(0, artistShownLimit);
    return (
      <>
        <RailTools q={q} setQ={setQ} sort={sort} toggleSort={() => setSort(sort === "count" ? "name" : "count")} placeholder="ui.app.filter_artists" />
        <nav className="rail-list" aria-label={t("ui.app.artist_list")}>
          <button
            className={`rail-row ${current ? "" : "active"}`}
            onClick={() => {
              params.delete("artist");
              setParams(params);
            }}
          >
            <span>{t("ui.app.all_artists")}</span>
            <span className="muted">{albums.length} {t("ui.app.albums")}</span>
          </button>
          {shown.map((r) => (
            <button
              key={r.id}
              className={`rail-row ${current === r.id ? "active" : ""}`}
              onClick={() => {
                const next = new URLSearchParams(params);
                next.set("artist", r.id);
                setParams(next);
              }}
              title={r.name}
            >
              <span className="ellipsis">{r.name}</span>
              <span className="muted">{r.n}</span>
            </button>
          ))}
          {matched.length > shown.length ? (
            <button className="rail-row rail-more" onClick={() => setArtistLimit({ key: filterKey, n: matched.length })}>
              <span>{t("ui.common.show_all")}</span>
              <span className="muted">{matched.length}</span>
            </button>
          ) : null}
          {!matched.length && rows.length ? <p className="rail-tip">{t("ui.app.no_matching_artists")}</p> : null}
        </nav>
      </>
    );
  }

  if (pathname === "/dirs") {
    const current = params.get("dir") || "";
    const flat = dirFlat;
    const shown = flat.slice(0, dirShownLimit);
    return (
      <>
        <RailTools q={q} setQ={setQ} placeholder="ui.app.filter_directories" />
        <nav className="rail-list" aria-label={t("ui.app.directory_list")}>
          <button
            className={`rail-row ${current ? "" : "active"}`}
            onClick={() => {
              params.delete("dir");
              setParams(params);
            }}
          >
            <span>{t("ui.app.all_directories")}</span>
            <span className="muted">{t("ui.app.roots", { n: dirTree.length })}</span>
          </button>
          {shown.map((n) => (
            <button
              key={n.path}
              className={`rail-row ${current === n.path ? "active" : ""}`}
              style={{ paddingLeft: 6 + n.depth * 12 }}
              onClick={() => {
                const next = new URLSearchParams(params);
                next.set("dir", n.path);
                setParams(next);
              }}
              title={n.path}
            >
              <span
                className={`rail-toggle${n.kids ? "" : " is-leaf"}`}
                role={n.kids ? "button" : undefined}
                aria-label={n.kids ? `${t(collapsedDirs.has(n.path) ? "ui.app.expand" : "ui.app.collapse")} ${n.name}` : undefined}
                onClick={(e) => {
                  if (!n.kids) return;
                  e.stopPropagation();
                  toggleDir(n.path);
                }}
              >
                {n.kids ? (collapsedDirs.has(n.path) ? "▸" : "▾") : ""}
              </span>
              <span className="ellipsis">{n.name}</span>
              <span className="muted">{n.count}</span>
            </button>
          ))}
          {flat.length > shown.length ? (
            <button className="rail-row rail-more" onClick={() => setDirLimit({ key: filterKey, n: flat.length })}>
              <span>{t("ui.common.show_all")}</span>
              <span className="muted">{flat.length}</span>
            </button>
          ) : null}
          {!flat.length && dirTree.length ? <p className="rail-tip">{t("ui.app.no_matching_folders")}</p> : null}
        </nav>
      </>
    );
  }

  if (pathname === "/pending") {
    const folders = pendingFolders(tools.pending).filter((f) => hit(f.dir));
    return (
      <>
        <RailTools q={q} setQ={setQ} placeholder="ui.app.filter_folders" />
        <nav className="rail-list" aria-label={t("ui.app.staging_folders")}>
          {tools.pendingError ? <p className="rail-tip">{trText(tools.pendingError)}</p> : null}
          {!tools.pendingError && !pendingFolders(tools.pending).length ? <p className="rail-tip">{t(tools.pendingLoading ? "ui.common.loading" : "ui.app.staging_folder_is_empty")}</p> : null}
          <button className={`rail-row ${tools.folder ? "" : "active"}`} onClick={() => tools.setFolder("")}>
            <span>{t("ui.app.all_folders")}</span>
            <span className="muted">{folders.reduce((n, f) => n + f.count, 0)}</span>
          </button>
          {folders.map((f) => (
            <button
              key={f.dir}
              className={`rail-row ${tools.folder === f.dir ? "active" : ""}`}
              onClick={() => tools.setFolder(f.dir)}
              title={f.dir}
            >
              <span className="ellipsis">{f.dir.split("/").pop() || f.dir}</span>
              <span className="muted">{f.count}</span>
            </button>
          ))}
        </nav>
      </>
    );
  }

  if (pathname === "/cue") {
    const dirs = Array.from(new Set(tools.cueItems.map((c) => cueDirOf(c.cue))))
      .filter((d) => hit(d));
    return (
      <>
        <RailTools q={q} setQ={setQ} placeholder="ui.app.filter_directories" />
        <nav className="rail-list" aria-label={t("ui.app.cue_folder")}>
          {tools.cueError ? <p className="rail-tip">{trText(tools.cueError)}</p> : null}
          {!tools.cueError && !tools.cueItems.length ? <p className="rail-tip">{t(tools.cueLoading ? "ui.app.scanning_2" : "ui.common.no_image_track_cue_found")}</p> : null}
          {dirs.map((d) => (
            <div key={d} className="rail-row" title={d || t("ui.app.root")}>
              <span className="ellipsis">{d.split("/").pop() || t("ui.app.root")}</span>
              <span className="muted">{tools.cueItems.filter((c) => cueInDir(c.cue, d)).length}</span>
            </div>
          ))}
        </nav>
      </>
    );
  }

  if (pathname === "/intake") {
    const scope = tools.intakeScope;
    return (
      <nav className="rail-list" aria-label={t("ui.app.intake_scope")}>
        <button className={`rail-row ${scope === "pending" ? "active" : ""}`} onClick={() => void tools.loadIntake("pending")}>
          <span>{t("ui.common.pending_confirmation")}</span>
          <span className="muted">{tools.intake?.queue ?? 0}</span>
        </button>
        <button className={`rail-row ${scope === "confirmed" ? "active" : ""}`} onClick={() => void tools.loadIntake("confirmed")}>
          <span>{t("ui.common.confirmed")}</span>
          <span className="muted">{tools.intake?.confirmed ?? 0}</span>
        </button>
      </nav>
    );
  }

  return <div className="rail-list" />;
}

/** 只读访客不需要的入口：目录页依赖本地路径，设置页全是管理员配置。 */
const VIEWER_HIDDEN_NAV = new Set(["/dirs", "/settings"]);

/** 是否应把当前路由重定向走：只读访客且权限已探明，访问隐藏入口时回到专辑页。 */
export function shouldRedirectViewer(loaded: boolean, role: string, pathname: string): boolean {
  return loaded && role === "viewer" && VIEWER_HIDDEN_NAV.has(pathname);
}

/** 路由器把 outlet 子树缓存在同一个元素引用上；只 cloneElement 最外层 Provider
 *  时 React 会跳过引用没变的页面元素，导致切语言后当前页不重渲染（要切页才刷新）。
 *  逐层克隆到叶子，强制当前页面用新语言重渲染，同时保持组件类型和内部状态不变。 */
function cloneOutletTree(node: ReactNode): ReactNode {
  if (Array.isArray(node)) return node.map(cloneOutletTree);
  if (!isValidElement(node)) return node;
  const children = (node.props as { children?: ReactNode }).children;
  if (children === undefined) return cloneElement(node);
  return cloneElement(node, undefined, cloneOutletTree(children));
}

/** 订阅语言状态并克隆当前路由元素，切语言时重渲染页面且不丢失页面内部状态。
 *  缓存最后一次克隆结果：轮询/状态变化导致 Shell 重渲染时直接复用同一元素，
 *  只有语言或路由 outlet 真正变化才重新克隆，避免每 6 秒整页白渲染一遍。 */
function LangOutlet() {
  const lang = useUi((s) => s.lang);
  const outlet = useOutlet();
  const child = outlet ? (outlet.props as { children?: ReactNode }).children : null;
  const cache = useRef<{ lang: string; child: ReactNode; element: ReactElement } | null>(null);
  if (!outlet) {
    cache.current = null;
    return null;
  }
  if (!cache.current || cache.current.lang !== lang || cache.current.child !== child) {
    cache.current = { lang, child, element: cloneOutletTree(outlet) as ReactElement };
  }
  return cache.current.element;
}

function Shell() {
  const stats = useStatus((s) => s.stats);
  const theme = useUi((s) => s.theme);
  const setTheme = useUi((s) => s.setTheme);
  const lang = useUi((s) => s.lang);
  const setLang = useUi((s) => s.setLang);
  const { pathname } = useLocation();
  const online = useStatus((s) => s.online);
  const scanJob = useStatus((s) => (s.running || []).find((j) => isScanJob(j)) || null);
  const navigate = useNavigate();
  // 只读访客不展示「乐库目录」「设置面板」入口；直接访问时回落到专辑页。
  // 注意要等 /api/health 探测完成（loaded=true）且明确是 viewer 才重定向：
  // 首屏 role=unknown 时管理员直接刷新这些页面不能被提前踢走。
  const canWrite = useCanWrite();
  const role = useAuth((s) => s.role);
  const authLoaded = useAuth((s) => s.loaded);
  useEffect(() => {
    if (shouldRedirectViewer(authLoaded, role, pathname)) navigate("/albums", { replace: true });
  }, [authLoaded, role, pathname, navigate]);
  // 扫描按钮旁边的小菜单：增量扫描 / 强制重新扫描（全量）。
  // 顶栏带 backdrop-filter，会把子元素的浮层裁在顶栏自己的盒子里；正文里
  // position: relative 的卡片（如入库统计的 .stat-card）又会盖在顶栏子树之上。
  // 所以和 MoreMenu 一样：portal 到 body、fixed 定位、按按钮位置夹进视口。
  const [scanPos, setScanPos] = useState<{ top: number; left: number } | null>(null);
  const scanAnchor = useRef<HTMLButtonElement | null>(null);
  // 手机窄屏：左栏藏起来，九项搬到页面底部横向导航；前面几页的“列表”改成底部抽屉。
  const [sheet, setSheet] = useState<"" | "list" | "more">("");
  const sheetLabel: MessageKey | "" = pathname.startsWith("/dirs")
    ? "ui.app.directory_tree"
    : pathname.startsWith("/albums") || pathname === "/"
      ? "ui.common.artist"
      : ["/pending", "/cue", "/intake"].some((p) => pathname.startsWith(p))
        ? "ui.common.filter"
        : "";
  const hasList = !!sheetLabel;
  // 手机底部只放最常用的五项，其余四项进“更多”，避免九个图标挤成横向长条。
  const PRIMARY = ["/albums", "/dirs", "/pending", "/jobs", "/settings"];
  const visibleNav = NAV.filter((n) => canWrite || !VIEWER_HIDDEN_NAV.has(n.to));
  const primaryNav = visibleNav.filter((n) => PRIMARY.includes(n.to));
  const moreNav = visibleNav.filter((n) => !PRIMARY.includes(n.to));
  const moreActive = moreNav.some((n) => pathname.startsWith(n.to));
  useEffect(() => {
    setSheet("");
  }, [pathname]);

  const startScan = async (full = false) => {
    try {
      await post("/api/scan", full ? { bi: "std", full: true } : { bi: "std" });
      // 不再强制跳任务列表：在曲库/专辑等页面点扫描时，页面位置不该被抢走。
      // 进度由顶栏「扫描中 xx%」和底部任务条（JobBar，/jobs 以外的页面都显示）承担，
      // 需要看日志或取消时点任务条即可过去。
      useUi.getState().toastOk(full ? "已开始强制全量重扫（进度见底部任务条）" : "已开始扫描音乐库（只处理新增/变更，进度见底部任务条）");
      // 立刻拉一次状态，任务条和顶栏进度条不用等下一次轮询才出现。
      void useStatus.getState().refresh();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  // 菜单尺寸与 .scan-menu 的 CSS 保持一致：宽 240，两条各两行 + 内边距约 132。
  const placeScan = () => {
    const el = scanAnchor.current;
    if (!el) return;
    setScanPos(
      placeAnchoredMenu(el.getBoundingClientRect(), { w: 240, h: 132 }, { w: window.innerWidth, h: window.innerHeight }),
    );
  };

  useEffect(() => {
    if (!scanPos) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node | null;
      if (scanAnchor.current?.contains(t)) return;
      if (t && (t as HTMLElement).closest?.(".scan-menu")) return;
      setScanPos(null);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setScanPos(null);
    const close = () => setScanPos(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [scanPos]);

  const startAuto = async () => {
    try {
      await post("/api/auto", {});
      useUi.getState().toastOk("已开始全自动整理");
      navigate("/jobs");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  const themes: Array<{ key: Theme; label: MessageKey }> = useMemo(
    () => [
      { key: "auto", label: "ui.app.theme_auto" },
      { key: "light", label: "ui.app.theme_light" },
      { key: "dark", label: "ui.app.theme_dark" },
    ],
    [],
  );

  const tabLabel = (n: NavItem) => (lang === "en" ? MOBILE_SHORT_EN[n.to] || t(n.label) : t(n.label));
  const scanning = !!scanJob && (scanJob.status === "running" || scanJob.status === "cancelling");
  const scanPct = jobPercent(scanJob);
  const scanNote = (scanJob ? trJobMessage(scanJob) : "") || t("ui.app.scanning_music_library");

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <img src="./ui-icon.png" alt="" className="logo" />
          <div>
            <h1>{t("ui.common.musiclibdoc")}</h1>
            <p className="muted">{t("ui.app.musiclibdoc_lyrics_tags_covers_auto")}</p>
          </div>
        </div>
        <dl className="stats">
          <div>
            <dt>{t("ui.common.track")}</dt>
            <dd>{stats.tracks ?? 0}</dd>
          </div>
          <div>
            <dt>{t("ui.common.no_lyrics")}</dt>
            <dd>{stats.missing ?? 0}</dd>
          </div>
          <div>
            <dt>{t("ui.common.serious")}</dt>
            <dd>{stats.bad ?? 0}</dd>
          </div>
          <div>
            <dt>{t("ui.common.warning")}</dt>
            <dd>{(stats.warn ?? 0) + (stats.info ?? 0)}</dd>
          </div>
          <div>
            <dt>{t("ui.common.ok")}</dt>
            <dd>{stats.ok ?? 0}</dd>
          </div>
        </dl>
        <div className="topbar-actions">
          {!online ? <span className="badge badge-bad">{t("ui.app.connection_interrupted_retrying")}</span> : null}
          <select className="btn ghost" value={lang} onChange={(e) => setLang(e.target.value as "zh-CN" | "en")} title={t("ui.app.switch_interface_language")}>
            <option value="zh-CN">{t("ui.common.text")}</option>
            <option value="en">English</option>
          </select>
          <select className="btn ghost" value={theme} onChange={(e) => setTheme(e.target.value as Theme)} title={t("ui.app.appearance_auto_light_dark")}>
            {themes.map((th) => (
              <option key={th.key} value={th.key}>
                {t(th.label)}
              </option>
            ))}
          </select>
          {hasList ? (
            <button className="btn ghost sheet-open" onClick={() => setSheet("list")} title={sheetLabel ? t("ui.app.open_panel", { label: t(sheetLabel) }) : ""}>
              {t(sheetLabel)}
            </button>
          ) : null}
          <div className="topbar-primary">
            {canWrite ? (
              <>
            <div className="scan-ctl">
              <button
                className={`btn scan-main${scanning ? " scanning" : ""}`}
                disabled={scanning}
                title={scanning ? `${scanNote} (${scanPct}%)` : t("ui.app.scan_only_new_and_changed")}
                onClick={() => void startScan(false)}
              >
                {scanning ? t("ui.app.scanning", { pct: scanPct }) : t("ui.app.scan_library")}
              </button>
              <button
                ref={scanAnchor}
                className="btn scan-caret"
                disabled={scanning}
                title={t("ui.app.more_scan_options")}
                aria-haspopup="menu"
                aria-expanded={!!scanPos}
                onClick={() => (scanPos ? setScanPos(null) : placeScan())}
              >
                ▾
              </button>
              {scanPos
                ? createPortal(
                    <div className="scan-menu" role="menu" style={{ top: scanPos.top, left: scanPos.left }}>
                      <button
                        className="scan-menu-item"
                        role="menuitem"
                        onClick={() => {
                          setScanPos(null);
                          void startScan(false);
                        }}
                      >
                        <strong>{t("ui.app.incremental_scan")}</strong>
                        <span>{t("ui.app.only_new_and_changed_files")}</span>
                      </button>
                      <button
                        className="scan-menu-item"
                        role="menuitem"
                        onClick={() => {
                          setScanPos(null);
                          void startScan(true);
                        }}
                      >
                        <strong>{t("ui.common.force_rescan")}</strong>
                        <span>{t("ui.app.ignore_existing_index_and_rescan")}</span>
                      </button>
                    </div>,
                    document.body,
                  )
                : null}
            </div>
            <button className="btn primary" onClick={() => void startAuto()}>
              {t("ui.common.full_auto_organize")}</button>
              </>
            ) : null}
          </div>
        </div>
        {scanning ? (
          <div className="scan-strip" title={scanNote} role="progressbar" aria-valuenow={scanPct} aria-valuemin={0} aria-valuemax={100}>
            <div className="bar" style={{ width: `${scanPct}%` }} />
            <span className="scan-strip-text">{scanNote} · {scanPct}%</span>
          </div>
        ) : null}
      </header>

      <div className="body">
        <aside className="rail">
          <nav className="rail-nav" aria-label={t("ui.app.navigation")}>
            {visibleNav.map((n) => (
              <NavLink key={n.to} to={n.to} className={({ isActive }) => `rail-item ${isActive ? "active" : ""}`}>
                <span className="rail-ico">{n.icon}</span>
                <span className="rail-label">{t(n.label)}</span>
              </NavLink>
            ))}
          </nav>
          <RailList />
        </aside>

        <main className="main">
          {/* 任务列表页自己已有任务进度卡片，顶部任务条不再重复显示，只保留下面那一个。 */}
          {pathname !== "/jobs" ? <JobBar /> : null}
          <Suspense fallback={<p className="muted">{t("ui.app.loading")}</p>}>
            <LangOutlet />
          </Suspense>
        </main>
      </div>

      <nav className="tabbar" aria-label={t("ui.app.bottom_navigation")}>
        {primaryNav.map((n) => (
          <NavLink key={n.to} to={n.to} className={({ isActive }) => `tab-item ${isActive ? "active" : ""}`}>
            <span className="rail-ico">{n.icon}</span>
            <span>{tabLabel(n)}</span>
          </NavLink>
        ))}
        <button className={`tab-item ${moreActive ? "active" : ""}`} onClick={() => setSheet("more")}>
          <span className="rail-ico">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
              <circle cx="6" cy="12" r="1.6" />
              <circle cx="12" cy="12" r="1.6" />
              <circle cx="18" cy="12" r="1.6" />
            </svg>
          </span>
          <span>{t("ui.app.more")}</span>
        </button>
      </nav>

      {sheet ? (
        <div className="sheet-backdrop" onClick={() => setSheet("")}>
          <div className="sheet" onClick={(e) => e.stopPropagation()}>
            <div className="sheet-head">
              <strong>{sheet === "more" ? t("ui.app.more_sections") : sheetLabel ? t(sheetLabel) : null}</strong>
              <button className="btn ghost" onClick={() => setSheet("")}>
                {t("ui.common.close")}</button>
            </div>
            {sheet === "more" ? (
              <nav className="rail-list">
                {moreNav.map((n) => (
                  <NavLink key={n.to} to={n.to} className={({ isActive }) => `rail-row ${isActive ? "active" : ""}`}>
                    <span className="rail-ico">{n.icon}</span>
                    <span>{t(n.label)}</span>
                  </NavLink>
                ))}
              </nav>
            ) : (
              <RailList />
            )}
          </div>
        </div>
      ) : null}

      <Toasts />
    </div>
  );
}

export default function App() {
  return (
    <Routes>
      <Route element={<Shell />}>
        <Route index element={<AlbumsView />} />
        <Route path="/albums" element={<AlbumsView />} />
        <Route path="/dirs" element={<DirsView />} />
        <Route path="/pending" element={<PendingView />} />
        <Route path="/cue" element={<CueView />} />
        <Route path="/intake" element={<IntakeView />} />
        <Route path="/stats" element={<StatsView />} />
        <Route path="/lossless" element={<LosslessView />} />
        <Route path="/jobs" element={<JobsView />} />
        <Route path="/settings" element={<SettingsView />} />
        <Route path="*" element={<AlbumsView />} />
      </Route>
    </Routes>
  );
}
