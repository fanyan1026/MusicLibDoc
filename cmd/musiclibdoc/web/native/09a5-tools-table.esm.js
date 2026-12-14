/* 原生 ES module 构建产物（源：web-src/09a5-tools-table.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a0-tools-categories.esm.js";

/*
 * @import cmd: on
 * @export tools: bindCatDirRows, renderCatDirRows
 * @import dom: $
 * @import i18n: tr
 * @import tools: catDirSeedRows, escapeAttr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
const { tr } = MLD.i18n;import { escapeAttr, catDirSeedRows } from "./09a0-tools-categories.esm.js";

/* 地区类别表渲染：可编辑的三列表格与行内改值。 */
export function renderCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box) return;
  if (!MLD.shared.catDirRows.length) MLD.shared.catDirRows = catDirSeedRows();
  const head = `<div class="catdir-row catdir-head"><span>${tr("地区类别")}</span><span>${tr("库里该类的文件夹叫什么")}</span><span>${tr("哪些国家码算这一类")}</span><span></span></div>`;
  const body = MLD.shared.catDirRows.map((r, i) => `<div class="catdir-row">
      <input type="text" data-i="${i}" data-k="cat" value="${escapeAttr(r.cat)}" placeholder="${tr("新类别")}">
      <input type="text" data-i="${i}" data-k="dir" value="${escapeAttr(r.dir)}" list="orgCatDirList" placeholder="${tr("选库里文件夹")}">
      <input type="text" data-i="${i}" data-k="codes" value="${escapeAttr(r.codes)}" placeholder="${tr("如 CN,HK")}">
      <button class="mini catdir-del" data-i="${i}" title="${tr("删掉这一类")}">${tr("删除")}</button>
    </div>`).join("");
  const hint = `<div class="catdir-hint">${tr("保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。")}</div>`;
  box.innerHTML = head + body + hint;
}

// 行内编辑直接写回 MLD.shared.catDirRows，保存时统一收集，不用逐行读 DOM。
export function bindCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.addEventListener("input", (e) => {
    const t = e.target;
    const i = Number(t.getAttribute("data-i"));
    const k = t.getAttribute("data-k");
    if (!k || !MLD.shared.catDirRows[i]) return;
    MLD.shared.catDirRows[i][k] = t.value;
  });
  box.addEventListener("click", (e) => {
    if (!e.target.classList.contains("catdir-del")) return;
    const i = Number(e.target.getAttribute("data-i"));
    MLD.shared.catDirRows.splice(i, 1);
    MLD.tools.renderCatDirRows();
  });
}

MLD.cmd.on("tools.renderCatDirRows", renderCatDirRows);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { bindCatDirRows, renderCatDirRows });
