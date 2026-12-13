(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, STAT_PAGE_SIZE } = MLD.core;
const { tr } = MLD.i18n;
const { tracksPending, statRows, hasInfoIssue } = MLD.library;

const STAT_LABEL = { all: tr("全部曲目"), missing: tr("缺少歌词"), bad: tr("严重问题"), warn: tr("警告提醒"), ok: tr("正常") };

function statRowHtml(t, al, opts) {
  // 没归入专辑的曲目名做成普通文本：以前是 data-open="" 的空链接，点了没反应像坏链接。
  // 目录模式下也一律不可点（跳到专辑要切浏览模式，容易把用户甩出当前视图）。
  const linkable = !(opts && opts.link === false) && !!(al && al.id);
  const st = ({ bad: tr("严重问题"), warn: tr("警告"), ok: hasInfoIssue(t) ? tr("提醒") : tr("正常") })[t.status] || (t.status || "");
  const iss = (t.issues || []).filter((i, idx, arr) => {
    const key = (i.label || i.code || "");
    return arr.findIndex(x => (x.label || x.code || "") === key) === idx;
  });
  return `<div class="stat-row">
    <div class="sr-check"><input type="checkbox" data-tk="${esc(t.id)}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      ${linkable ? `<a href="javascript:void(0)" data-open="${esc(al.id)}" class="sr-name">${esc(t.name)}</a>`
        : `<span class="sr-name">${esc(t.name)}</span>`}
      <div class="sr-sub">${t.duration ? Number(t.duration).toFixed(0) + "s · " : ""}${esc(t.title || "")}</div>
      <div class="sr-sub">${al ? esc(al.name) + " · " + esc(al.artist || "") : tr("未归入专辑")}${t.perfect ? ` · <span style="color:var(--lime)">${tr("已处理")}</span>` : ""}${t.instrumental ? tr(" · 纯音乐") : ""}${t.lyric_review ? ` · <span style="color:var(--amber)" title="${esc(t.lyric_review)}">${tr("待确认")}</span>` : ""}</div>
    </div>
    <div class="sr-mid">
      <span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span>
      <div class="sr-issues">${iss.length ? iss.map(i =>
        `<span class="issue sr-issue ${i.level === "high" ? "bad" : ""}" title="${esc(i.detail)}">${esc(i.label || i.code)}</span>`).join("") :
        '<span class="muted" style="font-size:12px">—</span>'}</div>
    </div>
    <div class="sr-tools" data-tools-for="${esc(t.id)}">${trackToolsHtml(t)}</div>
  </div>`;
}

function trackToolsHtml(t) {
  return MLD.detail.trackActionButtons(t, "data-ttool", { showAlbum: true });
}

/* 曲目行的动作按钮分发：统计页和目录页共用一份。
   以前两处各写一遍 14 个分支，新增动作只改一处就会在另一个视图里静默失效。 */
function handleTrackTool(act, id, el) {
  const t = S.tracks[id];
  if (act === "cand") return MLD.ui.openCandidates(id);
  if (act === "fix") return MLD.actions.fixTrackCode(id, el.getAttribute("data-code"));
  if (act === "renaudio") return MLD.actions.renameAudioTrack(id);
  if (act === "inst") return MLD.actions.flagTrack(id, "instrumental", !(t && t.manual && t.manual.instrumental));
  if (act === "perf") return MLD.actions.flagTrack(id, "perfect", !(t && t.perfect));
  if (act === "tag") return MLD.actions.scrapeTrackTags(id);
  if (act === "meta") return MLD.ui.openTrackMetaEditor(t || MLD.actions.trackById(id), null);
  if (act === "nb") return MLD.actions.flagTrack(id, "notbilingual", true);
  if (act === "unnb") return MLD.actions.flagTrack(id, "notbilingual", false);
  if (act === "inwrite") return MLD.actions.inlineWrite(id);
  if (act === "inexport") return MLD.actions.inlineExport(id);
  if (act === "preview") return MLD.ui.previewTrack(id);
  if (act === "edit") return MLD.ui.openEditor(id);
  if (act === "play") return MLD.ui.playTrack(id);
  if (act === "album" && t && t.album_id) return MLD.detail.openAlbum(t.album_id);
  return undefined;
}

function renderTrackResults() {
  // 曲目全量按需加载：还没拉过就先画占位并触发一次请求，拉完重绘；
  // 失败时给“重试”，不要把空表当成真的“0 首”。
  if (tracksPending($("#mainView"), () => MLD.main.renderMain())) { MLD.detail.setPager(""); return; }
  const kind = S.statKind || "warn";
  const label = STAT_LABEL[kind] || kind;
  const rows = statRows(kind);
  const pg = MLD.detail.pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const hint = kind === "missing"
    ? tr("口径：没有 .lrc 且未标记纯音乐的曲目（纯音乐写占位歌词后不再算缺歌词）。勾选或全选后，用上方「下载歌词」按专辑进入匹配/预览。")
    : kind === "bad"
      ? tr("严重问题：编码乱码、无时间轴。勾选或全选后，用上方「修复所选（仅严重）」只处理这两类问题。")
      : kind === "warn"
        ? tr("警告提醒：双语未整理、歌词没有抬头，以及不影响播放的低级别问题。上方只修警告类；「跳过并锁定」只改状态，不改歌词。")
        : kind === "ok"
          ? tr("正常：当前没有检测到问题。每行主按钮是「试听核对」，其他操作收在「更多」里。")
          : tr("勾选曲目后可批量修复、核对或标记；点曲目名跳到专辑，每行主按钮是当前最该做的下一步。");
  const artist = S.artistFilter ? (S.lib.artists || []).find(a => a.id === S.artistFilter) : null;
  const scope = artist ? `<div class="artist-scope">
      <div><span class="hint">${tr("当前范围")}</span> <strong>${esc(artist.name)}</strong> <span class="hint">· ${tr("{n} 首{label}", { n: rows.length, label: esc(label) })}</span></div>
      <button class="btn small ghost" data-clear-artist>${tr("清除范围")}</button>
    </div>` : "";
  $("#mainView").innerHTML = `${scope}
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(label)} <span class="tr-count">${tr("{n} 首", { n: rows.length })}</span></h2>
          <p class="hint muted">${hint}</p>
        </div>
        <div class="row-actions">
          <button class="btn small ghost" data-back>${tr("返回专辑")}</button>
        </div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(r => statRowHtml(r.t, r.al)).join("")}</div>` : `<div class="empty">${tr("当前库里没有「{label}」的曲目", { label: esc(label) })}</div>`}
    </div>`;
  MLD.detail.setPager(rows.length ? MLD.detail.pagerHtml(pg.page, pg.pages, rows.length, tr("首"), "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    MLD.main.updateSelInfo();
    MLD.main.renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    const open = e.target.closest("[data-open]");
    if (open) {
      const id = open.getAttribute("data-open");
      if (id) MLD.detail.openAlbum(id);
      return;
    }
    if (e.target.closest("[data-clear-artist]")) {
      S.artistFilter = "";
      S.lastScopeArtist = "";
      S.statKind = null;
      S.filter = "all";
      S.view = "albums";
      S.currentAlbum = null;
      MLD.tree.renderTree();
      MLD.main.renderMain();
      return;
    }
    if (e.target.closest("[data-back]")) {
      S.statKind = null; S.filter = "all"; S.view = "albums"; S.currentAlbum = null;
      MLD.main.renderMain();
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      handleTrackTool(tool.getAttribute("data-ttool"), id, tool);
      return;
    }
    const only = e.target.closest("[data-only]");
    if (only) {
      // 这两批曲目所在的专辑，切到专辑列表，只保留命中类目的的专辑
      S.statKind = null;
      S.filter = only.getAttribute("data-only");
      S.view = "albums"; S.currentAlbum = null; S.gridPage = 1;
      MLD.main.renderMain();
      window.scrollTo({ top: 0, behavior: "smooth" });
      return;
    }
  };
}

/* 目录视图的主视图：列出该目录（含子目录）下的曲目，共享 statRowHtml 的逐首操作 */
function renderDirTracks() {
  const dir = S.dirFilter;
  // 目录模式未选目录：显示引导，保持曲目列表视图，绝不回落到专辑网格。
  if (!dir) {
    $("#mainView").innerHTML = `<div class="empty" style="padding:48px 20px">
      <div style="font-size:16px;margin-bottom:8px">${tr("目录浏览模式")}</div>
      <div style="font-size:12.5px;line-height:1.8">${tr("从左侧目录树点一个文件夹，这里就会列出该文件夹（含子目录）的所有曲目。")}<br>${tr("此模式按文件真实路径取歌，不受专辑匹配分组影响。")}</div>
    </div>`;
    MLD.detail.setPager("");
    return;
  }
  // 目录树的曲目来自 /api/tracks，同样按需加载：占位期间不显示“这个目录下没有曲目”。
  if (tracksPending($("#mainView"), () => MLD.main.renderMain())) { MLD.detail.setPager(""); return; }
  const kwDir = S.dirSearch.trim().toLowerCase();
  const allDirRows = MLD.tree.tracksInDir(dir);
  // 右侧搜索框：按歌名 / 演唱者过滤当前目录（含子目录）的曲目，不影响左侧树和勾选。
  const rows = !kwDir ? allDirRows : allDirRows.filter(t =>
    (t.name || "").toLowerCase().includes(kwDir)
    || (t.title || "").toLowerCase().includes(kwDir)
    || (t.artist || "").toLowerCase().includes(kwDir)
    || (t.artist_main || "").toLowerCase().includes(kwDir));
  const pg = MLD.detail.pageMeta(rows.length, S.statPage, STAT_PAGE_SIZE);
  S.statPage = pg.page;
  const shown = rows.slice(pg.start, pg.end);
  const folderName = MLD.tree.coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const countLabel = kwDir
    ? tr("{show} / {total} 首", { show: rows.length, total: allDirRows.length })
    : tr("{n} 首", { n: allDirRows.length });
  $("#mainView").innerHTML = `
    <div class="track-results">
      <div class="tr-head">
        <div class="tr-title">
          <h2>${esc(folderName)} <span class="tr-count">${countLabel}</span></h2>
          <p class="hint muted">${tr("按文件夹真实路径取曲目（含子目录），不受专辑匹配分组影响。勾选曲目后可用右上角「快速修改标签」只改所选曲目。")}</p>
        </div>
        <div class="row-actions"><button class="btn small ghost" data-dir-back>${tr("返回目录树")}</button></div>
      </div>
      ${rows.length ? `<div class="stat-list" id="statList">${shown.map(t => statRowHtml(t, MLD.tree.albumOfTrack(t), { link: false })).join("")}</div>` : `<div class="empty">${kwDir ? tr("没有匹配的歌名 / 演唱者") : tr("这个目录下没有曲目")}</div>`}
    </div>`;
  MLD.detail.setPager(rows.length ? MLD.detail.pagerHtml(pg.page, pg.pages, rows.length, tr("首"), "spage") : "");
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    MLD.main.updateSelInfo();
    MLD.main.renderToolActions();
  }));
  const view = $("#mainView");
  view.onclick = e => {
    if (e.target.closest("[data-dir-back]")) {
      // 返回目录树引导页，仍留在目录模式（不跨到专辑模式）。
      S.dirFilter = "";
      MLD.main.renderMain();
      return;
    }
    const tool = e.target.closest("[data-ttool]");
    if (tool) {
      const id = tool.closest("[data-tools-for]").getAttribute("data-tools-for");
      handleTrackTool(tool.getAttribute("data-ttool"), id, tool);
      return;
    }
  };
}

/* 统计页与目录页的曲目列表、行内操作分发。 */
Object.assign(MLD.library, {
  renderTrackResults, renderDirTracks, handleTrackTool,
});
})(window.MLD = window.MLD || {});
