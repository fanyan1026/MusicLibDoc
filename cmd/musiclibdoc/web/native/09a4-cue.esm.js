/* 原生 ES module 构建产物（源：web-src/09a4-cue.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a1a-tool-init.esm.js";

/*
 * @import cmd: on
 * @export services: renderCueList, scanCue
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr, trApiItem
 * @import tools: renderToolFolders, toolFilteredItems
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trApiItem } = MLD.i18n;import { $, api, esc } from "./01-core.esm.js";
import { renderToolFolders, toolFilteredItems } from "./09a1a-tool-init.esm.js";

const S = MLD.state;

/* ---------------- CUE 处理：整轨 → 分轨；一轨一文件 → 补标签 + 改名 ----------------
 * 单 FILE 的 cue 是整轨，按时间点摊开；
 * 多 FILE 的 cue（一轨一个文件）本来就分好了，只按 cue 补标签、改名，文件留在原地，
 * 之后统一走「预览整理」按标签入库。
 */
export async function scanCue() {
  const body = $("#cueBody");
  const btn = $("#btnCueScan");
  S.cueData = null;
  renderToolFolders();
  if (body) body.innerHTML = `<div class="hint">${tr("正在扫描待整理目录里的 cue…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("扫描中…"); }
  try {
    const d = await api("/api/cue/list");
    renderCueList(d);
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("扫描失败"))}</div>`;
    S.cueData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("扫描待整理目录"); }
  }
}

export function renderCueList(d) {
  const body = $("#cueBody");
  if (!body) return;
  S.cueData = d;
  const all = d.items || [];
  renderToolFolders();
  const items = toolFilteredItems(d, "cue");
  if (!all.length) {
    body.innerHTML = tr("待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。");
    return;
  }
  if (!items.length) {
    body.innerHTML = tr("这个文件夹里没有可处理的 .cue。");
    return;
  }
  let html = '';
  for (const it of items) {
    if (it.error) {
      html += `<div class="hint" style="color:#a8720a">⚠ ${esc(it.name)}：${esc(trApiItem(it))}</div>`;
      continue;
    }
    if (it.mode === "tag") {
      // 一轨一个文件：不分割，补标签 + 改名，原地不动。
      html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
        `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ` +
        `<span style="color:#2f6b2f">${tr("一轨一个文件，不需要分割")}</span></div>` +
        `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
        `<button class="mini" data-cuetag="${esc(it.cue)}">${tr("补标签 + 改名")}</button>` +
        `<span class="hint org-res"></span></div>`;
      continue;
    }
    const audio = (it.audio || "").replace(/\\/g, "/").split("/").pop();
    html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
      `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ${tr("整轨 {audio}", { audio: esc(audio) })}</div>` +
      `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
      `<input class="org-dst cue-out" spellcheck="false" style="flex:1" value="${esc(it.out_dir || "")}" title="${tr("输出目录")}">` +
      `<button class="mini" data-cuesplit="${esc(it.cue)}" data-cueaudio="${esc(it.audio)}">${tr("分割")}</button>` +
      `<span class="hint org-res"></span></div>`;
  }
  body.innerHTML = html;
}

/* CUE 执行（补标签改名、分割与续切）在 09a4a 里，加载晚于本段，运行时取。 */

/* CUE 处理：扫描与列表渲染。 */

MLD.cmd.on("services.renderCueList", renderCueList);
MLD.cmd.on("services.scanCue", scanCue);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { renderCueList, scanCue });
