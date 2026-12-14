/* 原生 ES module 构建产物（源：web-src/03a-dir-tags.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./03-dir-tree.esm.js";
import "./03a1-dir-tags-form.esm.js";
import "./03b-dir-tree-norm.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";

/*
 * @export tree: openDirTagsEditor
 * @import actions: withDryRun
 * @import core: api, esc, toast
 * @import dom: $, $$
 * @import i18n: apiErrTexts, tr
 * @import library: loadLibrary

 * @import tree: coreNormPath, dirTagsFormHtml, renderTree, selectedTracksInDir
 * @import ui: hideModal, showModal
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { apiErrTexts, tr } = MLD.i18n;import { $, $$, api, esc, toast } from "./01-core.esm.js";
import { loadLibrary } from "./02-library.esm.js";
import { renderTree, selectedTracksInDir } from "./03-dir-tree.esm.js";
import { coreNormPath } from "./03b-dir-tree-norm.esm.js";
import { withDryRun } from "./06a-actions-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";

const S = MLD.state;
// 表单模板在 03a1-dir-tags-form，加载晚于本段：运行时取。
const dirTagsFormHtml = (...a) => MLD.tree.dirTagsFormHtml(...a);

const DIR_TAGS_COVER_MAX = 12 << 20; // 与后端 media.CoverEmbedMax 保持一致

export function openDirTagsEditor(dir, trackIds) {
  // trackIds 来自「专辑详情 → 整张改标签」：不改用户当前勾选状态，只改这一批。
  const tracks = Array.isArray(trackIds) && trackIds.length
    ? trackIds.map(x => (typeof x === "string" ? S.tracks[x] : x)).filter(Boolean)
    : selectedTracksInDir(dir);
  if (!tracks.length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
  const folderName = coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const writable = tracks.filter(t => t.tag_writable);
  const readonly = tracks.length - writable.length;
  const first = tracks[0] || {};
  const guessArtist = first.album_artist_tag || first.album_artist || first.artist || "";
  const preview = tracks.slice(0, 12).map(t => `<div class="cand-row" style="padding:3px 0">${esc(t.name || t.title || t.id)}</div>`).join("")
    + (tracks.length > 12 ? `<div class="hint muted" style="padding:3px 0">${tr("…还有 {n} 首", { n: tracks.length - 12 })}</div>` : "");
  let coverData = ""; // 选中的封面 data URL；空 = 不动封面
  showModal(tr("快速修改标签"), tr("文件夹：{path}", { path: coreNormPath(dir) }),
    dirTagsFormHtml({ path: coreNormPath(dir), folderName, guessArtist, tracks, writable, readonly, preview }));
  // 封面选择：本地读文件 → data URL 预览，不提前上传。
  const coverFile = $("#dteCoverFile");
  const showCover = (dataUrl) => {
    coverData = dataUrl || "";
    const img = $("#dteCoverImg"), empty = $("#dteCoverEmpty"), clear = $("#dteCoverClear");
    if (coverData) {
      img.src = coverData; img.style.display = "block"; empty.style.display = "none"; clear.style.display = "";
    } else {
      img.removeAttribute("src"); img.style.display = "none"; empty.style.display = ""; clear.style.display = "none";
      coverFile.value = "";
    }
  };
  $("#dteCoverPick").addEventListener("click", () => coverFile.click());
  $("#dteCoverClear").addEventListener("click", () => showCover(""));
  coverFile.addEventListener("change", () => {
    const f = coverFile.files && coverFile.files[0];
    if (!f) return;
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return toast(tr("只支持 jpg / png / webp 图片"), "err");
    if (f.size > DIR_TAGS_COVER_MAX) return toast(tr("图片太大（{mb}MB），上限 12MB", { mb: (f.size / 1048576).toFixed(1) }), "err");
    const rd = new FileReader();
    rd.onload = () => showCover(String(rd.result || ""));
    rd.onerror = () => toast(tr("读取图片失败"), "err");
    rd.readAsDataURL(f);
  });
  $$("#modalBody [data-dte]").forEach(b => b.addEventListener("click", async () => {
    if (b.getAttribute("data-dte") === "no") return hideModal();
    if (b.disabled) return;
    const albumName = ($("#dteAlbum") || {}).value.trim() || "";
    const albumArtist = ($("#dteArtist") || {}).value.trim() || "";
    const performer = ($("#dtePerformer") || {}).value.trim() || "";
    if (!albumName && !albumArtist && !performer && !coverData) return toast(tr("专辑名、专辑艺人、演唱者、封面至少填/选一个"), "err");
    const btn = b; btn.disabled = true; const old = btn.textContent; btn.textContent = tr("写入中…");
    try {
      const payload = withDryRun({ dir, ids: tracks.map(t => t.id), album_name: albumName, album_artist: albumArtist, artist: performer });
      if (coverData) {
        // 预检只需要「会有封面改动」这个事实：12MB 图 base64 后约 16MB，
        // 传一遍只为拿回“将会写入”，请求体和耗时都不划算。
        payload.has_cover = true;
        if (!payload.dry_run) payload.cover_data = coverData;
      }
      const r = await api("/api/tracks/tags/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await loadLibrary();
      renderTree(); MLD.cmd.run("main.render");
      const failed = r.failed || [];
      // 预检模式后端没写盘，必须如实说「未写入」，不能沿用「已写入」文案。
      if (r.dry_run) {
        toast(tr("预检：将写入 {n} 首（未写入）{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首会被跳过/失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      } else {
        toast(tr("已写入 {n} 首{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      }
      if (failed.length) MLD.cmd.run("ui.confirmDo", tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
    } catch (e) {
      toast(tr("写入失败：{error}", { error: e.message }), "err");
      btn.disabled = false; btn.textContent = old;
    }
  }));
}

/* 目录快速改标签：批量写专辑名/艺人/封面；表单模板见 03a1。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { openDirTagsEditor });
