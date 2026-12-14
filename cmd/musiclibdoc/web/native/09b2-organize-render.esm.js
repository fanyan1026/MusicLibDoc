/* 原生 ES module 构建产物（源：web-src/09b2-organize-render.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a1a-tool-init.esm.js";
import "./09b4-organize-labels.esm.js";

/*
 * @import cmd: on
 * @export organize: renderOrganizePreview
 * @import core: esc
 * @import dom: $
 * @import i18n: tr
 * @import organize: orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta
 * @import tools: currentToolFolder, toolFilteredItems, toolFolderLabel
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, esc } from "./01-core.esm.js";
import { currentToolFolder, toolFilteredItems, toolFolderLabel } from "./09a1a-tool-init.esm.js";
import { orgAlbumKey, orgAlbumLabel, orgBadge, orgCanPlace, orgPreviewMeta } from "./09b4-organize-labels.esm.js";

const S = MLD.state;
// 判定徽标/分组 key 在 09b4 里，加载晚于本段，统一走 MLD.organize 运行时取。

export function renderOrganizePreview(d) {
  const body = $("#orgPreviewBody");
  if (!body) return;
  S.orgPreviewData = d;
  const all = d.items || [];
  const items = toolFilteredItems(d, "organize");
  const s = d.summary || {};
  const name = (p) => {
    const t = (p || "").replace(/\\/g, "/");
    return t.slice(t.lastIndexOf("/") + 1);
  };
  let html = orgPreviewMeta(d, items.length);
  for (const w of (d.warnings || [])) {
    html += `<div class="hint" style="color:#a8720a">⚠ ${esc(w)}</div>`;
  }
  const folder = currentToolFolder("organize");
  if (folder) {
    html += `<div class="hint" style="font-size:12.5px">${tr("当前文件夹：{folder} · {n} 首", { folder: esc(toolFolderLabel(folder)), n: items.length })}</div>`;
  }
  if (!all.length) {
    body.innerHTML = html + `<div class="hint">${tr("待整理目录里没有可整理的音频文件。")}</div>`;
    return;
  }
  if (!items.length) {
    body.innerHTML = html + `<div class="hint">${tr("这个文件夹里没有可整理的音频。")}</div>`;
    return;
  }
  html += `<table class="org-table"><thead><tr><th style="width:20%">${tr("源文件")}</th><th>${tr("目标路径（可改）")}</th><th style="width:13%">${tr("判定")}</th><th style="width:15%">${tr("操作")}</th></tr></thead><tbody>`;
  // 按专辑分组：组头一行显示整张统计与「整张入库」，下面仍是可逐条改的明细。
  const shown = items.slice(0, 200);
  const groups = [];
  const groupIndex = new Map();
  for (const it of shown) {
    const key = orgAlbumKey(it);
    let g = groupIndex.get(key);
    if (!g) {
      g = { key, label: orgAlbumLabel(it), items: [], ok: 0, skip: 0 };
      groupIndex.set(key, g);
      groups.push(g);
    }
    g.items.push(it);
    if (orgCanPlace(it)) g.ok++; else g.skip++;
  }
  for (const g of groups) {
    html += `<tr class="org-album-row"><td colspan="4" style="background:rgba(127,127,127,.07);padding:8px 10px">`
      + `<b>${esc(g.label)}</b> <span class="hint" style="font-size:12px">${tr("共 {n} 首 · 可入库 {ok}", { n: g.items.length, ok: g.ok })}${g.skip ? tr(" · 跳过 {n}", { n: g.skip }) : ""}</span>`
      + `<button class="mini" style="margin-left:10px" data-orgalbum="${esc(g.key)}" data-orgalbumname="${esc(g.label)}"${g.ok ? "" : " disabled"}>${tr("整张入库")}</button>`
      + (g.items.length > 1
        ? `<button class="mini" style="margin-left:6px" data-orgalbumtag="${esc(g.key)}" data-orgalbumtaglabel="${esc(g.label)}">${tr("批量改标签")}</button>`
        : "")
      + `</td></tr>`;
    for (const it of g.items) {
      // 冲突原因和标签缺项是两件事，都要显示：以前 reason 把 notes 顶掉，
      // 撞了同名文件的行就看不到「标签缺专辑/艺人/标题」。
      const notes = (it.notes || []).length ? (it.notes || []).join("；") : "";
      const noteText = [it.reason, notes].filter(Boolean).join("；");
      const note = noteText
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px">${esc(noteText)}</div>`
        : "";
      // 目录重名比文件重名更隐蔽：库里同一张专辑已经有目录，模板只是年份写法不同，
      // 整理完就变成两个目录。这里必须显式提示，不能靠用户自己发现。
      const hint = it.dir_hint ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#a8720a">⚠ ${esc(it.dir_hint)}</div>` : "";
      // 复用了库里已有目录：这是「好事」，但用户得知道文件没进按模板算出的新目录。
      const reuse = it.reused
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#2f7a3e">${tr("已复用库里已有目录「{dir}」", { dir: esc(it.reused) })}</div>`
        : "";
      // 随行文件：歌词与封面会跟着一起进库。提前写出来，免得入完发现「怎么没有封面」。
      const side = (it.lyric || it.cover)
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#3a6ba5">${tr("随行：{list}", {
          list: [it.lyric ? tr("歌词 {name}", { name: it.lyric }) : "", it.cover ? tr("封面 {name}", { name: it.cover }) : ""].filter(Boolean).map(esc).join(" · "),
        })}</div>`
        : "";
      // 手动入库：路径是输入框，人可以直接改（比如标签算出来的专辑名不对，
      // 但你知道该放哪）。改完点「入库」按你给的路径走，服务端还会再校验一次。
      // blocked 优先于冲突：缺标题/专辑/艺人会落到「未知…」目录，哪怕目标正好
      // 撞了同名文件也不给入库入口，只留「改标签」。
      const blocked = !!it.blocked || it.conflict === "unknown" || it.conflict === "dup";
      const exists = it.conflict === "exists";
      const btn = blocked
        ? `<button class="mini" disabled title="${tr("先点左侧「改标签」补齐缺失项")}">${tr("需先修正")}</button>`
        : `<button class="mini" data-orgsrc="${esc(it.src)}" data-orgov="${exists ? 1 : 0}">${exists ? tr("覆盖入库") : tr("入库")}</button>`;
      html += `<tr><td>${esc(name(it.src))}</td>`
        + `<td><input class="org-dst" spellcheck="false" value="${esc(it.dst)}"${blocked ? " readonly" : ""}>${side}${note}${hint}${reuse}<div class="hint org-res"></div></td>`
        + `<td>${orgBadge(it)}</td><td class="org-ops">`
        + `<button class="mini" data-orgtag="${esc(it.src)}">${tr("改标签")}</button>${btn}</td></tr>`;
    }
  }
  html += '</tbody></table>';
  if (items.length > 200) html += `<div class="hint">${tr("表格只显示前 200 首，本次共 {n} 首。", { n: items.length })}</div>`;
  if (s.truncated) html += `<div class="hint">${tr("待整理目录里的文件超过预览上限，只算了一部分。")}</div>`;
  body.innerHTML = html;
}

/* 整理预览表格：分组、判定徽标、逐行路径与操作入口。 */

MLD.cmd.on("organize.renderOrganizePreview", renderOrganizePreview);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { renderOrganizePreview });
