/* 原生 ES module 构建产物（源：web-src/06c-actions-album.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02-library.esm.js";
import "./04c-album-actions.esm.js";
import "./06a-actions-core.esm.js";
import "./06b-download-fix.esm.js";

/*
 * @export actions: batchFixAlbums, batchFixTracks, fallbackAlbumTracks, matchAlbums, quickFix, resolveAlbums, verifyContent
 * @import actions: albumById, albumIsMatched, albumPlatformLabel, dryRunNow, localActionsFor, startJob, withDryRun
 * @import core: api, toast
 * @import i18n: tr

 * @import library: ensureAlbumTracks
 * @import main: selectedTrackIds
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { api, toast } from "./01-core.esm.js";
import { ensureAlbumTracks } from "./02-library.esm.js";
import { selectedTrackIds } from "./04c-album-actions.esm.js";
import { dryRunNow, localActionsFor, startJob, withDryRun } from "./06a-actions-core.esm.js";
import { albumById, albumIsMatched, albumPlatformLabel } from "./06b-download-fix.esm.js";

const S = MLD.state;
/* 专辑批量动作：匹配、核对、快速修复、批量修复 */
export async function resolveAlbums(ids, force) {
  if (!ids.length) return toast(tr("请先选择专辑"), "err");
  // 改为后台任务：后端在单次请求里串行访问外部平台，专辑多时会被飞牛网关
  // 超时掐断（504），前端拿到的不是 JSON 而是网关错误页。任务化后接口秒回，
  // 进度在任务条显示，完成提示由 watchJob 按 summary 定制。
  await startJob(api("/api/albums/resolve", {
    method: "POST",
    body: JSON.stringify({ album_ids: ids, force: !!force }),
  }), tr("自动匹配专辑"));
}

/* 专辑级匹配不到时的兜底：按专辑范围逐首检索候选，只补缺歌词，已有 .lrc 一律保留。 */
export async function fallbackAlbumTracks(albumIds) {
  if (!albumIds || !albumIds.length) return;
  try {
    await startJob(api("/api/download", {
      method: "POST",
      body: JSON.stringify(withDryRun({ album_ids: albumIds, mode: "missing" })),
    }), tr("单曲匹配歌词"));
  } catch (e) {
    toast(tr("单曲匹配提交失败：{error}", { error: e.message }), "err");
  }
}

export async function verifyContent(ids, trackIds) {
  try {
    const body = trackIds && trackIds.length ? { ids: trackIds } : (ids && ids.length ? { album_ids: ids } : {});
    const job = await api("/api/verify", {
      method: "POST",
      body: JSON.stringify(body),
    });
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
  } catch (e) {
    toast(e.message, "err");
  }
}

export async function quickFix(codes, ids, extra, trackIds) {
  const scope = {};
  if (trackIds && trackIds.length) scope.ids = trackIds;
  else if (ids && ids.length) scope.album_ids = ids;
  else if (S.selArtists.size) scope.artist_ids = Array.from(S.selArtists);
  // 显式传当前勾选状态：漏传时后端一键修复默认预检，看起来就是「没勾也写不进去」
  scope.dry_run = dryRunNow();
  scope.zh = S.zhMode || "off";
  scope.bi = S.bi || "std";
  scope.fill_meta = true;
  if (extra) Object.assign(scope, extra);
  const body = Array.isArray(codes) ? Object.assign({ codes }, scope) : Object.assign({ code: codes }, scope);
  try {
    const job = await api("/api/fix/quick", {
      method: "POST", body: JSON.stringify(body),
    });
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
  } catch (e) {
    toast(e.message, "err");
  }
}

export async function batchFixTracks(codes, onlyIds) {
  const ids = onlyIds || selectedTrackIds();
  if (!ids.length) return toast(tr("先勾选或全选曲目"), "err");
  await quickFix(codes, [], { zh: S.zhMode }, ids);
}

export async function batchFixAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const albums = (S.lib.albums || []).filter(a => ids.includes(a.id));
  const tids = [];
  const failed = [];
  for (const al of albums) {
    await ensureAlbumTracks(al.id);
    // 读不出曲目不能当「没有问题」跳过：那样会在用户不知情时只修一半专辑。
    if (!Array.isArray(al.tracks)) { failed.push(al.name || al.id); continue; }
    al.tracks.forEach(t => {
      if (localActionsFor(t).length) tids.push(t.id);
    });
  }
  if (failed.length) {
    const shown = failed.slice(0, 3).join("、") + (failed.length > 3 ? "…" : "");
    return toast(tr("有 {n} 张专辑的曲目读取失败（{shown}），本次未提交修复；请稍后重试或刷新曲库", { n: failed.length, shown }), "err");
  }
  if (!tids.length) return toast(tr("选中的专辑没有可本地修复的问题"));
  // 不再把整张专辑的动作并集发给后端：每首歌按自己的 issue 决定修复动作，
  // 避免一首歌的 replace_lyric 被套到整张专辑。
  await startJob(api("/api/fix", {
    method: "POST", body: JSON.stringify(withDryRun({ ids: tids }))
  }), tr("批量修复"));
}

export async function matchAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const unmatched = ids.map(id => albumById(id)).filter(al => al && !albumIsMatched(al)).map(al => al.id);
  if (!unmatched.length) {
    return toast(tr("已匹配{platform} · {name}；要换版本请用「手动匹配专辑」", { platform: albumPlatformLabel(albumById(ids[0])), name: (albumById(ids[0]) && albumById(ids[0]).name) || "" }));
  }
  // 卡片「匹配专辑」= 自动匹配逻辑：不再先弹版本列表，直接搜最佳结果并记录。
  await resolveAlbums(unmatched, true);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */

MLD.cmd.on("actions.resolveAlbums", resolveAlbums);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { batchFixAlbums, batchFixTracks, fallbackAlbumTracks, matchAlbums, quickFix, resolveAlbums, verifyContent });
