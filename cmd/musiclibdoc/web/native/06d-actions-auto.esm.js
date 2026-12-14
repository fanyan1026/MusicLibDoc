/* 原生 ES module 构建产物（源：web-src/06d-actions-auto.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./06a-actions-core.esm.js";
import "./07b-meta-editor.esm.js";

/*
 * @export actions: autoProcessAlbums, confirmAlbumSuggestion, previewAlbumTags, scrapeAlbumTags, scrapeTrackTags
 * @import actions: startJob, withDryRun
 * @import core: api, toast
 * @import i18n: tr
 * @import library: ensureAlbumTracks, loadLibrary

 * @import ui: openAlbumTagPreview
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { api, toast } from "./01-core.esm.js";
import { ensureAlbumTracks, loadLibrary } from "./02-library.esm.js";
import { startJob, withDryRun } from "./06a-actions-core.esm.js";
import { openAlbumTagPreview } from "./07b-meta-editor.esm.js";

const S = MLD.state;
/* 自动处理与标签刮削：确认建议、自动处理、标签预览/刮削 */
// 「待确认」徽标旁的一键确认：直接采用自动匹配留下的建议版本，
// 只写专辑映射（manual=true），不下载歌词、不写标签。
export async function confirmAlbumSuggestion(al) {
  if (!al || al.state !== "review" || !al.suggest) return toast(tr("没有可确认的建议版本"), "err");
  if (!al.platform_id || !al.name_source) {
    return toast(tr("建议版本缺少平台信息，请点「手动选版本」重新选一次"), "err");
  }
  try {
    await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: al.id,
      name: al.suggest,
      artist: al.artist || "",
      year: al.year || 0,
      source: al.name_source,
      album_meta_id: al.platform_id,
      tracks_total: al.tracks_total || 0,
      score: al.meta_score || 0,
      title_rate: al.title_rate || 0,
      download: false,
    }) });
  } catch (e) {
    // 提交阶段失败：服务端确实没改成。
    return toast(tr("确认失败：{error}", { error: e.message || tr("请求失败") }), "err");
  }
  toast(tr("已确认匹配「{name}」", { name: al.suggest }));
  try {
    await loadLibrary();
    MLD.cmd.run("main.render");
  } catch (e) {
    // 已经写入成功，只是列表没刷新出来：不要报「确认失败」让人重复点。
    toast(tr("已确认匹配，但刷新列表失败，请刷新页面查看"), "warn");
  }
}

export async function autoProcessAlbums(ids, label) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const body = withDryRun({
    local_fix: true,
    download: true,
    tag_fix: false,
    album_match: true,
    instrumental: true,
    fill_meta: true,
    zh_convert: S.zhMode === "t2s",
    zh: S.zhMode,
    bi: S.bi || "std",
    album_ids: ids,
    title: label || tr("自动处理（{n} 张专辑）", { n: ids.length }),
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label || tr("自动处理 {n} 张专辑", { n: ids.length }));
}

export async function previewAlbumTags(albumId) {
  const found = (S.lib.albums || []).find(a => a.id === albumId);
  if (!found) return toast(tr("专辑不存在"), "err");
  // 首屏是骨架数据（不带 tracks），直接在卡片上点「刮削标签」会拿到空曲目表，
  // 提交后写入 0 首还不报错。预览前先按 album_id 补拉一次曲目。
  const al = (await ensureAlbumTracks(albumId)) || found;
  let d;
  try {
    d = await api("/api/album/tag/preview?album_id=" + encodeURIComponent(albumId));
  } catch (e) {
    return toast(tr("读取刮削结果失败：{error}", { error: e.message }), "err");
  }
  openAlbumTagPreview(al, d);
}

export async function scrapeAlbumTags(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  // 单张专辑先展示刮削结果，用户确认/修改后再写；批量仍走原来的直接刮削。
  if (ids.length === 1) return previewAlbumTags(ids[0]);
  const label = tr("刮削标签与封面（{n} 张专辑）", { n: ids.length });
  // 必须走 withDryRun：勾了「仅预检不写入」时后端 tag_fix 默认仍会真写标签和封面。
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, album_ids: ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

export async function scrapeTrackTags(idOrIds) {
  const ids = Array.isArray(idOrIds) ? idOrIds : (idOrIds ? [idOrIds] : []);
  if (!ids.length) return;
  const label = tr("刮削标签与封面（{n} 首）", { n: ids.length });
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { autoProcessAlbums, confirmAlbumSuggestion, previewAlbumTags, scrapeAlbumTags, scrapeTrackTags });
