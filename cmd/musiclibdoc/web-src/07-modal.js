/*
 * @export ui: hideModal, isCurrentModalRequest, showModal
 * @import actions: cancelModalJobs
 * @import dom: $
 * @import shared: modalRequestSeq
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;

function showModal(title, sub, html, footer) {
  const request = ++MLD.shared.modalRequestSeq;
  $("#modalTitle").textContent = title;
  $("#modalSub").textContent = sub || "";
  $("#modalBody").innerHTML = html;
  const foot = $("#modalFoot");
  if (foot) {
    foot.innerHTML = footer || "";
    foot.classList.toggle("hidden", !footer);
  }
  $("#modal").classList.remove("hidden");
  return request;
}

function isCurrentModalRequest(request) {
  return request === MLD.shared.modalRequestSeq && !$("#modal").classList.contains("hidden");
}

function hideModal() {
  const closing = MLD.shared.modalRequestSeq;
  MLD.shared.modalRequestSeq++;
  // 关闭弹窗即取消它启动的后台查询任务（查询类任务只为渲染弹窗，关了就没意义）。
  MLD.actions.cancelModalJobs(closing);
  if (S.player) { try { S.player.pause(); } catch (e) {} S.player = null; }
  $("#modal").classList.add("hidden");
}

/* 弹窗基础入口：所有弹窗共用，业务模块按需取本地别名。 */
window.MLD = window.MLD || {};
MLD.ui = MLD.ui || {};
MLD.ui.showModal = showModal;
MLD.ui.hideModal = hideModal;
MLD.ui.isCurrentModalRequest = isCurrentModalRequest;
})(window.MLD = window.MLD || {});
