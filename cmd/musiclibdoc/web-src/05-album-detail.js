(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, mediaUrl, toast } = MLD.core;
const { tr } = MLD.i18n;

/* ---------------- 手机端布局开关 ---------------- */
function isNarrow() {
  try { return window.matchMedia("(max-width: 720px)").matches; } catch (e) { return false; }
}
function setSidebar(open) {
  document.body.classList.toggle("side-open", !!open);
  const b = $("#btnSidebar");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
}
function setMoreTools(open) {
  const box = $("#menuSettings");
  if (!box) return;
  box.classList.toggle("more-open", open);
  const b = $("#btnMoreTools");
  if (b) b.setAttribute("aria-expanded", open ? "true" : "false");
  if (b) b.textContent = open ? tr("收起设置") : tr("更多设置");
}

async function openAlbum(id) {
  S.currentAlbum = id;
  S.view = "detail";
  S.filter = "all";
  S.statKind = null;
  if (isNarrow()) setSidebar(false);
  MLD.main.renderMenu();
  // 曲目明细不在首屏下发：先画专辑头，补拉曲目后再画曲目列表。
  S.detailLoading = true;
  renderDetail();
  await MLD.library.ensureAlbumTracks(id);
  // 补拉期间用户可能已切回网格或打开了另一张专辑：此时不能再画这张旧视图，
  // 也不能把新专辑的 detailLoading 提前清掉。
  if (S.view !== "detail" || S.currentAlbum !== id) return;
  S.detailLoading = false;
  renderDetail();
}

function albumDetailPlan(al) {
  const ui = MLD.main.albumUiState(al);
  let primary, secondary;
  if (!ui.matched) {
    primary = { act: "autoresolve", label: tr("匹配专辑"), title: tr("只建立平台专辑映射，不下载歌词") };
    // 未匹配也保留下载入口：先选平台专辑（元数据），再进入歌词预览。
    secondary = { act: "dlalbum", label: tr("下载歌词"), title: tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘") };
  } else {
    primary = {
      act: "dlalbum",
      label: ui.missing ? tr("下载歌词（补缺 {n} 首）", { n: ui.missing }) : tr("下载歌词"),
      title: tr("按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘"),
    };
    secondary = { act: "verifyalbum", label: tr("核对歌词"), title: tr("只读核对，不改文件") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled });
  };
  add("versions", tr("手动选版本"), tr("从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」"));
  add("tagalbum", tr("刮削标签与封面"), tr("先读取平台结果，逐首确认/修改后再写入；不改歌词"));
  add("editalbumtags", tr("整张改标签"), tr("把这张专辑的所有曲目一起改专辑名、专辑艺人、演唱者与封面；标题和轨号不动"));
  if (ui.fixable) add("fixalbum", tr("修复本专辑（{n} 首）", { n: ui.fixable }), tr("只做本地确定性修复"));
  add("verifyalbum", tr("核对歌词"), tr("只读核对，不改文件"));
  if (ui.matched) add("redownloadalbum", tr("强制重新下载"), tr("覆盖整张专辑的非锁定歌词；先在预览里确认"), false);
  if (ui.matched) add("unmatchalbum", tr("取消匹配"), tr("清除平台匹配，恢复为未匹配；不动音频标签和歌词"));
  return { primary, secondary, more };
}

function renderDetail() {
  MLD.detail.setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return MLD.detail.renderGrid(); }
  $("#mainView").innerHTML = `
    <div class="detail-head">
      ${al.cover ? `<img src="${mediaUrl(al.cover)}" onerror="this.style.display='none'">` : ""}
      <div>
        <h2>${esc(al.name)} ${MLD.main.albumStateTags(al)}</h2>
        <p>${esc(al.artist)} · ${tr("{n} 首", { n: al.stats.tracks })}${(al.discs || 0) > 1 ? tr(" · {n} 碟（已合并不拆分）", { n: al.discs }) : ""} · ${tr("{n} 首缺歌词 · {issues} 处问题", { n: al.stats.missing, issues: al.stats.issues })}</p>
        ${(al.songs_total || 0) > 0 && al.stats.tracks > al.songs_total ? `<p style="font-size:12px;color:var(--amber);margin:2px 0 0">${tr("提醒：本地 {local} 首，平台专辑 {platform} 首；多出的 {extra} 首没有平台槽位，不会按歌名换源。", { local: al.stats.tracks, platform: al.songs_total, extra: al.stats.tracks - al.songs_total })}</p>` : ""}
        ${al.name_source ? `<p class="muted" style="font-size:12px">${tr("专辑名来源：{source}", { source: esc(al.name_source) })}${al.platform_id ? " · id " + esc(al.platform_id) : ""}${al.year ? " · " + al.year : ""}${al.dir_name && al.dir_name !== al.name ? tr("｜文件夹名：{name}", { name: esc(al.dir_name) }) : ""}</p>` : ""}
        <p class="muted" style="font-size:12px">${esc(al.dir || al.path || "")}</p>
      </div>
      <div class="spacer"></div>
      <div class="detail-actions-wrap">
        <button class="btn small ghost" data-act="back">${tr("← 返回专辑")}</button>
        ${(() => {
          const plan = albumDetailPlan(al);
          const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
          return `<div class="row-actions">${all.map((x, i) =>
            `<button class="btn small ${i === 0 ? "primary" : "ghost"}" data-act="${x.act}"${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`).join("")}</div>`;
        })()}
      </div>
    </div>
    <div class="stat-list album-track-list">
      ${S.detailLoading ? `<div class="empty">${tr("正在读取曲目…")}</div>` : (al.tracks || []).map(t => MLD.detail.albumTrackCardHtml(t, al)).join("")}
    </div>`;
  $$("#mainView [data-act]").forEach(b => b.addEventListener("click", () => {
    const act = b.getAttribute("data-act");
    if (act === "back") { S.view = "albums"; S.currentAlbum = null; S.selTracks.clear(); S.filter = "all"; S.statKind = null; MLD.main.renderMain(); }
    else if (act === "dlalbum") MLD.main.openAlbumPlan([al.id], false, "download");
    else if (act === "redownloadalbum") MLD.actions.downloadAlbumFlow(al.id, { forceAll: true });
    else if (act === "autoresolve") MLD.actions.autoMatchAlbum(al);
    else if (act === "confirmalbum") MLD.actions.confirmAlbumSuggestion(al);
    else if (act === "versions") MLD.actions.openVersions(al.id, { matchOnly: true });
    else if (act === "unmatchalbum") MLD.actions.unmatchAlbum(al);
    else if (act === "fixalbum") MLD.actions.fixAlbum(al);
    else if (act === "tagalbum") MLD.actions.scrapeAlbumTags([al.id]);
    else if (act === "editalbumtags") {
      // 整张改标签：把这张专辑的曲目直接交给批量编辑器，不改用户当前的勾选。
      const dir = al.dir || al.path || "";
      if (!dir) toast(tr("这张专辑没有目录路径，无法整张改标签"), "err");
      else MLD.tree.openDirTagsEditor(dir, (al.tracks || []).map(t => S.tracks[t.id] || t));
    }
    else if (act === "verifyalbum") MLD.actions.verifyContent([al.id]);
    else if (act === "cand") MLD.ui.openCandidates(b.getAttribute("data-track"));
    else if (act === "preview") MLD.ui.previewTrack(b.getAttribute("data-track"));
    else if (act === "edit") MLD.ui.openEditor(b.getAttribute("data-track"));
    else if (act === "play") MLD.ui.playTrack(b.getAttribute("data-track"));
    else if (act === "fix") MLD.actions.fixTrackCode(b.getAttribute("data-track"), b.getAttribute("data-code"));
    else if (act === "inwrite") MLD.actions.inlineWrite(b.getAttribute("data-track"));
    else if (act === "inexport") MLD.actions.inlineExport(b.getAttribute("data-track"));
    else if (act === "inst" || act === "uninst") {
      const id = b.getAttribute("data-track"), current = MLD.actions.trackById(id);
      MLD.actions.flagTrack(id, "instrumental", act === "uninst" ? false : !(current && current.manual && current.manual.instrumental));
    } else if (act === "perf" || act === "unperf") {
      const id = b.getAttribute("data-track"), current = MLD.actions.trackById(id);
      MLD.actions.flagTrack(id, "perfect", act === "unperf" ? false : !(current && current.perfect));
    }
    else if (act === "nb") MLD.actions.flagTrack(b.getAttribute("data-track"), "notbilingual", true);
    else if (act === "unnb") MLD.actions.flagTrack(b.getAttribute("data-track"), "notbilingual", false);
    else if (act === "tag") MLD.actions.scrapeTrackTags(b.getAttribute("data-track"));
    else if (act === "renaudio") MLD.actions.renameAudioTrack(b.getAttribute("data-track"));
    else if (act === "meta") MLD.ui.openTrackMetaEditor(MLD.actions.trackById(b.getAttribute("data-track")), null);
  }));
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    MLD.main.updateSelInfo();
  }));
}

/* ---------------- 动作 ---------------- */
function confirmDo(title, bodyHtml, okText, onOk) {
  // 统一确认框：只能点「关闭」或点确认按钮关掉（1.8.31 起遮罩点击一律不关）
  MLD.ui.showModal(title, "", `
    <div class="hint" style="font-size:14px;line-height:1.8">${bodyHtml}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-cfm="no">${tr("取消")}</button>
      <button class="btn small primary" data-cfm="yes">${esc(okText || tr("确定"))}</button>
    </div>`);
  $$("#modalBody [data-cfm]").forEach(b => b.addEventListener("click", () => {
    const yes = b.getAttribute("data-cfm") === "yes";
    MLD.ui.hideModal();
    if (yes) onOk();
  }));
}

/* 专辑详情页、手机端布局、整张动作计划与确认框。 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, {
  isNarrow, setSidebar, setMoreTools, openAlbum, albumDetailPlan, renderDetail,
});
MLD.ui = MLD.ui || {};
MLD.ui.confirmDo = confirmDo;
})(window.MLD = window.MLD || {});
