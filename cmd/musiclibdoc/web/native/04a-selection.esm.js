/* 原生 ES module 构建产物（源：web-src/04a-selection.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";

/*
 * @export main: albumScopeIds, flagTracks, markAlbums, patchLocalTrack, showFlagSkipped, updateSelInfo
 * @import actions: withDryRun
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr, trApiItem, trId, trServer
 * @import library: ensureAlbumTracks

 * @import ui: showModal
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trApiItem, trId, trServer } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { ensureAlbumTracks } from "./02-library.esm.js";
import { withDryRun } from "./06a-actions-core.esm.js";
import { showModal } from "./07-modal.esm.js";

const S = MLD.state;
/* 选中状态与批量标记：选择信息、局部回写、批量标记、专辑标记 */
export function updateSelInfo() {
  const n = S.selAlbums.size, m = S.selTracks.size;
  const parts = [];
  if (n) parts.push(tr("{n} 张专辑", { n }));
  if (m) parts.push(tr("{n} 首曲目", { n: m }));
  $("#selInfo").textContent = parts.length ? tr("已选 {items}", { items: parts.join(" / ") }) : tr("未选择");
  const dl = $("#btnAlbumDownload");
  if (dl) dl.textContent = n ? tr("匹配 {n} 张专辑", { n }) : tr("整专辑匹配歌词");
}

/* 标记接口会立刻返回最新记录；先就地更新，避免 /api/library 缓存慢一拍导致“点了没反应” */
export function patchLocalTrack(view) {
  if (!view || !view.id) return;
  const t = S.tracks[view.id];
  if (t) Object.assign(t, view);
  ((S.lib || {}).albums || []).forEach(a => {
    (a.tracks || []).forEach(x => { if (x.id === view.id) Object.assign(x, view); });
  });
}

export async function flagTracks(ids, flag, value) {
  const label = { perfect: tr("标记已处理"), instrumental: tr("标记纯音乐"), notbilingual: tr("标记不是双语"), clear: tr("取消标记") }[flag] || tr("标记");
  if (!ids.length) return toast(tr("先勾选曲目"), "err");
  try {
    // 批量标记必须跟单曲标记一样尊重「仅预检不写入」：后端 dry_run 缺省是实写，
    // 漏传时勾了预检也会真的写标记和占位歌词。
    const r = await api("/api/track/flag-batch", {
      method: "POST", body: JSON.stringify(withDryRun({ ids, flag, value }))
    });
    const msg = r.message_code
      ? trApiItem({ error_code: r.message_code, error_params: r.message_params, error: r.message })
      : (trServer(r.message) || tr("{action}完成", { action: label }));
    toast(msg, r.skipped && r.skipped.length ? "err" : "ok");
    if (Array.isArray(r.skipped) && r.skipped.length) showFlagSkipped(label, r.skipped);
    S.selTracks.clear();
    (r.tracks || []).forEach(patchLocalTrack);
    MLD.cmd.run("main.render");
    MLD.cmd.run("settings.refreshData");
  } catch (e) { toast(tr("{action}失败：{error}", { action: label, error: e.message }), "err"); }
}

/* 批量标记里没写进去的曲目：逐条给出结构化原因，避免只看到一句「跳过 N 首」。 */
export function showFlagSkipped(label, rows) {
  const body = rows.slice(0, 100).map(s => `<tr><td>${esc(s.name || s.id || "")}</td><td>${esc(trApiItem({
    error_code: s.reason_code, error_params: s.reason_params, error: s.reason
  }))}</td></tr>`).join("");
  // 表格只列前 100 条，超出时在副标题里说清楚还剩多少，不要静默截断。
  const sub = tr("{label} · {n} 首", { label, n: rows.length }) +
    (rows.length > 100 ? " · " + trId("ui.batch.skip.more", "其余 {n} 条未显示", { n: rows.length - 100 }) : "");
  showModal(tr("跳过"), sub, `
    <div class="hint">${trId("ui.batch.skip.hint", "这些曲目没有写入标记，修正后可以重新勾选再操作。")}</div>
    <table><thead><tr><th>${tr("曲目")}</th><th>${trId("ui.batch.skip.reason", "原因")}</th></tr></thead><tbody>${body}</tbody></table>`);
}

export async function markAlbums(ids, flag, value) {
  if (!ids.length) return toast(tr("先勾选专辑"), "err");
  const tids = [];
  for (const al of (S.lib.albums || []).filter(a => ids.includes(a.id))) {
    await ensureAlbumTracks(al.id);
    (al.tracks || []).forEach(t => tids.push(t.id));
  }
  if (!tids.length) return toast(tr("选中的专辑没有曲目"), "err");
  await flagTracks(tids, flag, value);
}

export function albumScopeIds() {
  if (S.selAlbums.size) return Array.from(S.selAlbums);
  if (S.currentAlbum) return [S.currentAlbum];
  return [];
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */

MLD.cmd.on("main.patchLocalTrack", patchLocalTrack);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumScopeIds, flagTracks, markAlbums, patchLocalTrack, showFlagSkipped, updateSelInfo });
