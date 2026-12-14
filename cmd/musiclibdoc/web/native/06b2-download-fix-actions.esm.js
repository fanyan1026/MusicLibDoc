/* 原生 ES module 构建产物（源：web-src/06b2-download-fix-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./06a-actions-core.esm.js";
import "./06b-download-fix.esm.js";
import "./06c-actions-album.esm.js";

/*
 * @export actions: downloadAlbums, downloadTracks, fixAlbum, fixTrackCode, fixTracks, renameAudioTrack
 * @import actions: albumById, albumIsMatched, localActionsFor, quickFix, startJob, withDryRun
 * @import core: api, toast
 * @import i18n: tr
 * @import library: ensureAlbumTracks
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { api, toast } from "./01-core.esm.js";
import { ensureAlbumTracks } from "./02-library.esm.js";
import { localActionsFor, startJob, withDryRun } from "./06a-actions-core.esm.js";
import { albumById, albumIsMatched } from "./06b-download-fix.esm.js";
import { quickFix } from "./06c-actions-album.esm.js";

const S = MLD.state;

export async function downloadAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  // 批量下载不再逐张弹计划窗：直接进后台任务。
  // 未匹配的专辑先走平台专辑匹配（元数据），已匹配的直接按现有平台专辑补缺/补时间轴。
  const needMatch = ids.some(id => {
    const al = albumById(id);
    return al && !albumIsMatched(al);
  });
  const body = withDryRun({
    local_fix: false,
    download: true,
    tag_fix: false,
    album_match: needMatch,
    instrumental: false,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    album_ids: ids,
    title: tr("下载歌词（{n} 张专辑）", { n: ids.length }),
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }),
    tr("下载歌词（{n} 张专辑）", { n: ids.length }));
}

export async function downloadTracks(ids) {
  if (!ids.length) return toast(tr("先勾选或全选缺歌词的曲目"), "err");
  // 缺歌词页不直接写盘：先按专辑归组，走“匹配专辑 → 预览补缺”的计划。
  const albumIds = [];
  ids.forEach(id => {
    const t = S.tracks[id];
    if (t && t.album_id && !albumIds.includes(t.album_id)) albumIds.push(t.album_id);
  });
  if (!albumIds.length) return toast(tr("这些曲目没有所属专辑信息"), "err");
  MLD.cmd.run("main.openAlbumPlan", albumIds, false, "download");
}

export async function fixAlbum(al) {
  if (!al) return;
  if (al.id) await ensureAlbumTracks(al.id);
  if (!Array.isArray(al.tracks)) {
    return toast(tr("读取这张专辑的曲目失败：{error}，请刷新后重试", { error: al.tracksError || tr("未知原因") }), "err");
  }
  const ids = [];
  (al.tracks || []).forEach(t => {
    if (localActionsFor(t).length) ids.push(t.id);
  });
  if (!ids.length) return toast(tr("这张专辑没有可本地修复的问题"));
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids }))
  }), tr("修复本专辑"));
}

export async function fixTracks(ids) {
  const tracks = ids.map(id => S.tracks[id]).filter(Boolean);
  if (!tracks.some(t => localActionsFor(t).length)) return toast(tr("该曲目没有可本地修复的问题"));
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids })),
  }), tr("修复"));
}

export async function fixTrackCode(id, code) {
  // 行内「修复标签 / 整理双语」只修当前这一种问题，不顺手把同曲其它问题一起改。
  if (!code) return fixTracks([id]);
  await quickFix(code, [], { zh: S.zhMode }, [id]);
}

export async function renameAudioTrack(id) {
  if (!S.config.rename_audio_with_lrc) {
    return toast(tr("请先在设置里开启「允许重命名音频文件」"), "err");
  }
  await startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(withDryRun({ ids: [id], actions: ["rename_audio"] })),
  }), tr("重命名音频"), () => MLD.cmd.run("settings.refreshData"));
}

/* 批量下载、专辑/曲目修复与重命名音频。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { downloadAlbums, downloadTracks, fixAlbum, fixTrackCode, fixTracks, renameAudioTrack });
