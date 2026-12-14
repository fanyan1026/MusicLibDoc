/* 原生 ES module 构建产物（源：web-src/06e1-version-search.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./01b-platforms.esm.js";

/*
 * @export actions: bindVersionSearch, versionSearchHtml

 * @import core: esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import platforms: albumPlatformChoices, platLabel
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, toast } from "./01-core.esm.js";
const { tr } = MLD.i18n;import { albumPlatformChoices, platLabel } from "./01b-platforms.esm.js";

/* 专辑版本手动查询条：表单渲染与回车/按钮绑定 */
export function versionSearchHtml(v) {
  const q = v || {};
  const plat = String(q.platforms || "all");
  // 可选平台来自注册表里「有专辑能力」的源：以后加平台不用回来改这段；
  // 取值用注册表 name，后端 SourceByAny 同时认 name / 展示名 / 别名。
  const choices = albumPlatformChoices();
  const opts = [`<option value="all"${plat === "all" ? " selected" : ""}>${tr("全部平台都查")}</option>`]
    .concat(choices.map(p => {
      const sel = plat === p.name || plat === p.label ? " selected" : "";
      return `<option value="${esc(p.name)}"${sel}>${esc(platLabel(p.name))}</option>`;
    }));
  return `<div class="vsearch">
    <div class="hint">${tr("名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。")}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mVName" type="text" placeholder="${tr("专辑名，如 光辉岁月-二十周年精选")}" value="${esc(q.name || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mVArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc(q.artist || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("查询平台")}</span><select id="mVPlat">
        ${opts.join("\n        ")}
      </select></label>
      <button class="btn small primary" id="mVGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

export function bindVersionSearch(albumId, q2) {
  const goBtn = $("#mVGo");
  if (!goBtn) return;
  goBtn.addEventListener("click", () => {
    const name = ($("#mVName") && $("#mVName").value || "").trim();
    const who = ($("#mVArtist") && $("#mVArtist").value || "").trim();
    const plat = ($("#mVPlat") && $("#mVPlat").value) || "all";
    if (!name && !who) return toast(tr("先填一个专辑名或歌手名"), "err");
    MLD.cmd.run("actions.openVersions", albumId, { album_name: name, artist: who, platforms: plat, matchOnly: q2.matchOnly });
  });
  ["mVName", "mVArtist"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") goBtn.click(); });
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */


/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { bindVersionSearch, versionSearchHtml });
