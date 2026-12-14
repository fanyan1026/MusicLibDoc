/* 原生 ES module 构建产物（源：web-src/04c1-fix-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./04c-album-actions.esm.js";
import "./06a-actions-core.esm.js";
import "./06c-actions-album.esm.js";

/*
 * @export main: autoDownloadForFix, batchFixSelected
 * @import actions: batchFixTracks, withDryRun
 * @import core: api, toast
 * @import i18n: tr

 * @import main: selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @import cmd: run
 */

const { tr } = MLD.i18n;import { api, toast } from "./01-core.esm.js";
import { selectedDownloadTrackIds, selectedIssueCodes, selectedTrackIds } from "./04c-album-actions.esm.js";
import { withDryRun } from "./06a-actions-core.esm.js";
import { batchFixTracks } from "./06c-actions-album.esm.js";

const S = MLD.state;

/* 批量修复：本地修歌词 + 顺手补下载。 */
// 修复按钮的"顺手下载"：只开 download，其余阶段全关；自动匹配平台专辑，
// 不弹选版本/预览确认。后端下载分支自带纯音乐/锁定歌词跳过 + 下载前二次确认，
// 不会覆盖已校对歌词。与本地修复任务互不互斥，两个任务条并行推进。
export async function autoDownloadForFix(ids) {
  const body = withDryRun({
    ids,
    download: true,
    local_fix: false,
    tag_fix: false,
    instrumental: false,
    album_match: true,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    title: tr("补歌词（{n} 首：缺歌词/无时间轴）", { n: ids.length }),
  });
  try {
    const job = await api("/api/auto", { method: "POST", body: JSON.stringify(body) });
    if (job && job.id) MLD.cmd.run("jobs.watch", job);
    return true;
  } catch (e) {
    // 已有下载任务在跑时后端返回 409：不算失败，提示用户稍后手动补。
    if (/已有.*任务|正在/.test(e.message || "")) {
      toast(tr("已有下载任务在进行；这批缺歌词/无时间轴曲目请用「下载歌词」按钮补"), "err");
    } else {
      toast(tr("自动补歌词失败：{error}", { error: (e.message || "") }), "err");
    }
    return false;
  }
}

export async function batchFixSelected(kind) {
  const codes = selectedIssueCodes(kind);
  const dlIds = kind === "high" ? selectedDownloadTrackIds() : []; // 缺歌词/无时间轴都是 high
  if (!codes.length && !dlIds.length) {
    return toast(kind === "high" ? tr("所选曲目没有可修复的问题") : tr("所选曲目没有可修复的警告问题"), "err");
  }
  if (codes.length) {
    // 同一首既本地可修又需下载（如编码乱码+无时间轴）时排除出本地修复：
    // 下载任务会写整份带时间轴的 UTF-8 歌词，顺带解决编码问题；两个任务并行
    // 写同一 .lrc 时，本地的 ActConvertEncoding 读旧内容写回会覆盖掉新歌词。
    const localIds = dlIds.length ? selectedTrackIds().filter(id => !dlIds.includes(id)) : undefined;
    if (!localIds || localIds.length) await batchFixTracks(codes, localIds);
  }
  if (dlIds.length) await autoDownloadForFix(dlIds);
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { autoDownloadForFix, batchFixSelected });
