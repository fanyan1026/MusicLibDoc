/* 最近入库列表：作用域页签计数与左栏条目渲染（含专辑分组、分页「加载更早」）。
 * 详情面板在 09c1-intake-detail（加载早于本段）。
 * @export intake: renderIntakeList, renderIntakeScopeTabs
 * @import core: esc
 * @import dom: $, $$
 * @import i18n: tr
 * @import cmd: run
 * @import intake: intakeAlbumKey, intakeAlbumName, intakeSideTag, intakeTitleOf
 */
(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc } = MLD.core;
const { tr } = MLD.i18n;
const { intakeAlbumKey, intakeAlbumName, intakeTitleOf, intakeSideTag } = MLD.intake;

function renderIntakeScopeTabs() {
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "pending";
  const pendingN = $("#intakePendingN");
  const confirmedN = $("#intakeConfirmedN");
  if (pendingN) pendingN.textContent = String(Number(S.intakeCount || 0));
  if (confirmedN) confirmedN.textContent = String(Number(S.intakeConfirmedCount || 0));
  $$("#intakeScopeTabs [data-intake-scope]").forEach(btn => {
    const active = btn.getAttribute("data-intake-scope") === scope;
    btn.classList.toggle("primary", active);
    btn.classList.toggle("ghost", !active);
  });
}

function renderIntakeList() {
  const box = $("#toolTree");
  if (!box) return;
  if (S.intakeQueue === null) { box.innerHTML = `<div class="empty">${tr("读取失败，重新进入本页重试。")}</div>`; return; }
  if (S.intakeQueue === undefined) { box.innerHTML = `<div class="empty">${tr("正在读取最近入库…")}</div>`; return; }
  const items = S.intakeQueue || [];
  if (!items.length) {
    box.innerHTML = S.intakeScope === "confirmed"
      ? `<div class="empty">${tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，30 天内仍可取消确认或撤销。")}</div>`
      : `<div class="empty">${tr("没有待确认的自动入库曲目。")}</div>`;
    return;
  }
  let html = "";
  const seenKeys = new Set();
  for (const it of items) {
    const key = intakeAlbumKey(it);
    if (!seenKeys.has(key)) {
      const n = Number(it.album_count || items.filter(x => intakeAlbumKey(x) === key).length);
      html += `<div class="hint" style="padding:8px 10px 2px;font-size:12px;font-weight:600;opacity:.85">`
        + `${esc(intakeAlbumName(it))} <span style="font-weight:400;opacity:.7">· ${tr("{n} 首", { n })}</span></div>`;
      seenKeys.add(key);    }
    html += `<button class="tool-folder${it.id === S.intakeSel ? " active" : ""}" data-intake-id="${esc(it.id)}" title="${esc(it.dst || "")}">` +
      `${esc(intakeTitleOf(it))}<span class="n">${esc(intakeSideTag(it))}</span></button>`;
  }
  if (S.intakeHasMore) {
    html += `<div class="hint" style="padding:10px 10px 4px;text-align:center">`
      + `${tr("已加载 {loaded} / {total} 条", { loaded: items.length, total: Number(S.intakeTotal || 0) })}</div>`
      + `<div style="padding:0 10px 10px"><button class="btn ghost" id="intakeMore" style="width:100%">${tr("加载更早")}</button></div>`;
  }
  box.innerHTML = html;
  const more = $("#intakeMore");
  if (more) more.addEventListener("click", () => {
    more.disabled = true;
    more.textContent = tr("加载中…");
    MLD.cmd.run("intake.loadQueue", true);
  });
}

/* 最近入库列表与页签渲染。 */
Object.assign(MLD.intake, {
  renderIntakeScopeTabs, renderIntakeList,
});
})(window.MLD = window.MLD || {});
