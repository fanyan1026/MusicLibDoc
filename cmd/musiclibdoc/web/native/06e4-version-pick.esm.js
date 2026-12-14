/* 原生 ES module 构建产物（源：web-src/06e4-version-pick.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./06b-download-fix.esm.js";
import "./07-modal.esm.js";

/*
 * @export actions: pickAlbumVersion
 * @import actions: previewAlbumDownload
 * @import core: api, toast
 * @import dom: $$
 * @import i18n: tr
 * @import library: loadLibrary

 * @import ui: hideModal, isCurrentModalRequest
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $$, api, toast } from "./01-core.esm.js";
import { loadLibrary } from "./02-library.esm.js";
import { previewAlbumDownload } from "./06b-download-fix.esm.js";
import { hideModal, isCurrentModalRequest } from "./07-modal.esm.js";

/* 选版提交：禁用候选按钮、记录平台映射、刷新曲库并衔接下载预览 */
export async function pickAlbumVersion(albumId, v, q2, request) {
  // 连点不同版本会并发发多个 /api/album/name，最终存下哪个取决于服务端完成顺序，
  // 不一定是用户最后点的那个。提交期间把所有候选按钮一起禁用。
  const btns = $$("#modalBody [data-pick], #modalBody [data-manual], #vTrackFallback");
  if (btns.some(b => b.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  try {
    toast(tr("正在记录平台专辑匹配…"));
    const r = await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: albumId, name: v.name, artist: v.artist, year: v.year,
      source: v.source, album_meta_id: v.id, tracks_total: v.tracks_total,
      score: v.score || 0, title_rate: v.title_rate || 0,
      download: false,
    }) });
    if (!isCurrentModalRequest(request)) return;
    hideModal();
    const afterClose = MLD.shared.modalRequestSeq;
    await loadLibrary(); MLD.cmd.run("main.render");
    const base = tr("已设为「{name}」{year}{songs}", {
      name: v.name,
      year: v.year ? tr("（{year}）", { year: v.year }) : "",
      songs: r.songs ? tr(" · 平台曲目 {n}", { n: r.songs }) : "",
    });
    toast(base);
    // 曲库刷新期间若已打开其它弹窗，旧选版流程不得再抢回弹窗。
    if (!q2.matchOnly && afterClose === MLD.shared.modalRequestSeq) previewAlbumDownload(albumId, {});
  } catch (e) {
    toast(tr("设置失败：{error}", { error: e.message }), "err");
    if (isCurrentModalRequest(request)) btns.forEach(b => { b.disabled = false; });
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { pickAlbumVersion });
