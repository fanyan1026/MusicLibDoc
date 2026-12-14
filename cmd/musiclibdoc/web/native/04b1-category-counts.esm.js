/* 原生 ES module 构建产物（源：web-src/04b1-category-counts.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./02a-library-stats.esm.js";

/*
 * @export main: MENU_TABS, categoryCounts
 * @import i18n: tr
 * @import library: hasInfoIssue
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { hasInfoIssue } from "./02a-library-stats.esm.js";

const S = MLD.state;

/* 类目菜单：八个主类目，动作栏只显示当前类目的按钮 */
export const MENU_TABS = [
  ["all", tr("全部专辑")], ["none", tr("未匹配")], ["review", tr("待确认")], ["matched", tr("已匹配")],
  ["missing", tr("缺少歌词")], ["bad", tr("严重问题")], ["warn", tr("警告提醒")], ["ok", tr("正常")]
];

export function categoryCounts(scopeId = S.artistFilter) {
  const all = S.lib.albums || [];
  const albums = scopeId ? all.filter(al => al.artist_id === scopeId) : all;
  const albumIDs = new Set(albums.map(al => al.id));
  const c = { all: albums.length, none: 0, review: 0, matched: 0, missing: 0, bad: 0, warn: 0, ok: 0 };
  albums.forEach(al => {
    const state = al.state || "";
    if (state === "none") c.none++;
    else if (state === "review") c.review++;
    else c.matched++;
  });
  // 曲目全量还没按需加载（首屏只看专辑网格）时用专辑自带统计汇总：
  // 后端的 ok/bad/warn/missing/info 与这里逐首计的口径相同，不必为此先拉全部曲目。
  if (!S.tracksReady) {
    albums.forEach(al => {
      const st = al.stats || {};
      c.missing += Number(st.missing) || 0;
      c.bad += Number(st.bad) || 0;
      c.warn += (Number(st.warn) || 0) + (Number(st.info) || 0);
      c.ok += Number(st.ok) || 0;
    });
    return c;
  }
  Object.values(S.tracks || {}).forEach(t => {
    if (scopeId && !albumIDs.has(t.album_id)) return;
    const inst = !!t.instrumental || !!(t.manual && t.manual.instrumental);
    const st = t.status || "ok";
    if (!t.lrc_path && !inst) c.missing++;
    if (st === "bad") c.bad++;
    else if (st === "warn") c.warn++;
    else if (st === "ok") {
      if (hasInfoIssue(t)) c.warn++;
      else c.ok++;
    }
  });
  return c;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { MENU_TABS, categoryCounts });
