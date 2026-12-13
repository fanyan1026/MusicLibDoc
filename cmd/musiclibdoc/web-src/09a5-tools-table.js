/*
 * @import cmd: on
 * @export tools: bindCatDirRows, renderCatDirRows
 * @import dom: $
 * @import i18n: tr
 * @import tools: catDirSeedRows, escapeAttr
 */
(function (MLD) {
const { $ } = MLD.dom;
const { tr } = MLD.i18n;
const { escapeAttr, catDirSeedRows } = MLD.tools;

/* 地区类别表渲染：可编辑的三列表格与行内改值。 */
function renderCatDirRows() {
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
function bindCatDirRows() {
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

Object.assign(MLD.tools, { renderCatDirRows, bindCatDirRows });

MLD.cmd.on("tools.renderCatDirRows", renderCatDirRows);
})(window.MLD = window.MLD || {});
