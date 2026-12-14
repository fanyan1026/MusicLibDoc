/* 原生 ES module 构建产物（源：web-src/09e2-auto-modal.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";
import "./09h1-settings-open.esm.js";

/*
 * @export pages.settings: openAutoModal
 * @import actions: startJob
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr

 * @import settings: openDrawer
 * @import ui: hideModal, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { startJob } from "./06a-actions-core.esm.js";
import { hideModal, showModal } from "./07-modal.esm.js";
import { openDrawer } from "./09h1-settings-open.esm.js";

const S = MLD.state;

/* ---------------- 全自动弹窗 ---------------- */
export function openAutoModal() {
  if (!(S.config.music_dirs || []).length) {
    toast(tr("请先在「目录设置」里添加音乐库路径"), "err");
    return openDrawer();
  }
  const scope = S.selAlbums.size;
  showModal(tr("全自动整理"), tr("全库走完整流程：扫描 → 专辑匹配 → 纯音乐 → 下载/补轴 → 本地修复 → 简繁/中英/抬头"), `
    <div class="checks">
      <label><input type="checkbox" id="autoDry"> ${tr("仅预检，不写入任何文件")}</label>
      <label><input type="checkbox" id="autoLocal" checked> ${tr("本地修复：乱码、时间轴、文件名、重复行，并统一简繁/中英/抬头")}</label>
      <label><input type="checkbox" id="autoDl" checked> ${tr("匹配缺失歌词 / 已有歌词但无时间轴（智能择优源）")}</label>
      <label><input type="checkbox" id="autoAlbum" checked> ${tr("先自动匹配平台专辑；失败后按单曲逐首补")}</label>
      <label><input type="checkbox" id="autoInst" checked> ${tr("纯音乐自动写占位歌词")}</label>
      <label><input type="checkbox" id="autoMeta" checked> ${tr("自动补齐歌词抬头（ti / ar / al）")}</label>
      <label><input type="checkbox" id="autoTag"> ${tr("同时刮削音频标签 / 封面（会改写音频文件并嵌入封面）")}</label>
      <label><input type="checkbox" id="autoScope" ${scope ? "" : "disabled"} ${scope ? "checked" : ""}> ${tr("仅处理已选 {n} 张专辑（不勾选则整个音乐库）", { n: scope || 0 })}</label>
    </div>
    <div class="hint">${tr("简繁：{zh}；中英：{bi}。真正写入前会在原目录留底并做写后校验，校验不过自动还原；勾选「仅预检」则只报告计划，不改任何文件。", {
      zh: esc({off: tr("不转换"), t2s: tr("繁转简"), s2t: tr("简转繁")}[S.zhMode] || S.zhMode),
      bi: esc({inter: tr("交错"), merge: tr("合并"), std: tr("标准")}[S.bi] || S.bi),
    })}</div>
    <div class="cand-foot"><button class="btn small ghost" id="autoCancel">${tr("取消")}</button>
      <button class="btn primary" id="autoStart">${tr("开始整理")}</button></div>`);
  $("#autoCancel").addEventListener("click", () => hideModal());
  $("#autoStart").addEventListener("click", async () => {
    const body = {
      dry_run: $("#autoDry").checked,
      local_fix: $("#autoLocal").checked,
      download: $("#autoDl").checked,
      tag_fix: $("#autoTag").checked,
      album_match: $("#autoAlbum").checked,
      instrumental: $("#autoInst").checked,
      fill_meta: $("#autoMeta").checked,
      zh_convert: S.zhMode === "t2s",
      zh: S.zhMode,
      bi: S.bi || "std",
    };
    if ($("#autoScope").checked && S.selAlbums.size) body.album_ids = Array.from(S.selAlbums);
    hideModal();
    await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), tr("启动全自动"));
  });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { openAutoModal });
