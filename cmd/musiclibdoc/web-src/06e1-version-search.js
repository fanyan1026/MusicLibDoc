/*
 * @export actions: bindVersionSearch, versionSearchHtml
 * @import actions: openVersions
 * @import core: esc, toast
 * @import dom: $
 * @import i18n: tr
 */
(function (MLD) {
const { $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr } = MLD.i18n;
/* 专辑版本手动查询条：表单渲染与回车/按钮绑定 */
function versionSearchHtml(v) {
  const q = v || {};
  const plat = ["all", "qq", "netease"].includes(q.platforms) ? q.platforms : "all";
  return `<div class="vsearch">
    <div class="hint">${tr("名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。")}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mVName" type="text" placeholder="${tr("专辑名，如 光辉岁月-二十周年精选")}" value="${esc(q.name || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mVArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc(q.artist || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("查询平台")}</span><select id="mVPlat">
        <option value="all"${plat === "all" ? " selected" : ""}>${tr("两个平台都查")}</option>
        <option value="qq"${plat === "qq" ? " selected" : ""}>${tr("只查 QQ音乐")}</option>
        <option value="netease"${plat === "netease" ? " selected" : ""}>${tr("只查 网易云")}</option>
      </select></label>
      <button class="btn small primary" id="mVGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

function bindVersionSearch(albumId, q2) {
  const goBtn = $("#mVGo");
  if (!goBtn) return;
  goBtn.addEventListener("click", () => {
    const name = ($("#mVName") && $("#mVName").value || "").trim();
    const who = ($("#mVArtist") && $("#mVArtist").value || "").trim();
    const plat = ($("#mVPlat") && $("#mVPlat").value) || "all";
    if (!name && !who) return toast(tr("先填一个专辑名或歌手名"), "err");
    MLD.actions.openVersions(albumId, { album_name: name, artist: who, platforms: plat, matchOnly: q2.matchOnly });
  });
  ["mVName", "mVArtist"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") goBtn.click(); });
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { versionSearchHtml, bindVersionSearch });
})(window.MLD = window.MLD || {});
