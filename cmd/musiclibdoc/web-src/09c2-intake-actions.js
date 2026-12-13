/*
 * @export intake: initIntakeTool, saveIntakePath, setIntakeScope, triggerIntakeScan
 * @import actions: startJob
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr, trOrganizeNote
 * @import cmd: run
 * @import intake: renderIntakeDetail, renderIntakeList, renderIntakeScopeTabs
 * @import tools: renderToolFolders
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { api, toast } = MLD.core;
const { tr, trOrganizeNote } = MLD.i18n;
const { renderIntakeScopeTabs, renderIntakeList, renderIntakeDetail } = MLD.intake;

function initIntakeTool() {
  MLD.tools.renderToolFolders();
  renderIntakeScopeTabs();
  // 进入页面先丢掉上一次的局部缓存：不在页面时只拉 1 条用于计数，
  // 直接拿它渲染会把完整队列画成一首。
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeList();
  renderIntakeDetail();
  MLD.cmd.run("intake.loadQueue");
}

function setIntakeScope(scope) {
  const next = scope === "confirmed" ? "confirmed" : "pending";
  if (S.intakeScope === next) return;
  S.intakeScope = next;
  S.intakeSel = null;
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeScopeTabs();
  renderIntakeList();
  renderIntakeDetail();
  MLD.cmd.run("intake.loadQueue");
}

function intakeResBox() { return $("#intakeRes"); }

async function saveIntakePath(it) {
  const input = $("#intakeDst");
  const res = intakeResBox();
  const dst = input ? input.value.trim() : "";
  if (!dst) { if (res) { res.style.color = "#c0392b"; res.textContent = tr("路径不能为空"); } return; }
  if (dst === it.dst) { if (res) { res.style.color = ""; res.textContent = tr("路径没有变化"); } return; }
  const ask = tr("把这首歌从\n{src}\n移动到\n{dst}\n\n歌词会一起移动，库里已有同名文件时不会覆盖。确定？", { src: it.dst, dst });
  if (!window.confirm(ask)) return;
  if (res) { res.style.color = ""; res.textContent = tr("移动中…"); }
  try {
    const d = await api("/api/intake/move", { method: "POST", body: JSON.stringify({ id: it.id, dst }) });
    if (!d || d.status !== "placed") {
      if (res) { res.style.color = "#a8720a"; res.textContent = tr("未移动：{why}", { why: (d && (trOrganizeNote(d) || d.status)) || tr("未知原因") }); }
      return;
    }
    toast(tr("已移动，正在重新扫描曲库更新索引"));
    await MLD.cmd.run("intake.loadQueue");
    triggerIntakeScan();
  } catch (e) {
    // 错误提示必须用 toast：#intakeRes 会被随后的 renderIntakeDetail 整体重建，
    // 写在节点上的文字会瞬间消失。
    const msg = (e && e.message) || String(e);
    if (Number(e && e.status) === 409) {
      toast(msg, "warn");
    } else {
      toast(tr("移动失败：{error}", { error: msg }), "err");
    }
    await MLD.cmd.run("intake.loadQueue");
  }
}

function triggerIntakeScan() {
  // 移动/改标签后曲库索引还指着旧路径或旧标签，必须重扫一次才对得上。
  if (typeof MLD.actions.startJob !== "function") return;
  MLD.actions.startJob(api("/api/scan", { method: "POST", body: JSON.stringify({ bi: S.bi || "std" }) }), tr("扫描曲库"));
}

/* 最近入库动作：初始化、范围切换、保存新路径与重扫。 */
Object.assign(MLD.intake, {
  initIntakeTool, setIntakeScope, saveIntakePath, triggerIntakeScan,
});
})(window.MLD = window.MLD || {});
