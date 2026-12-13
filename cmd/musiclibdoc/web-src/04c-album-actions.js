(function (MLD) {
const S = MLD.state;
const { $$ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;
/* 专辑动作与问题选择：专辑状态、卡片动作、问题码、打开处理计划 */
function selectedTrackIds() {
  return Array.from(S.selTracks);
}

/* 专辑状态统一口径：页面按钮只读这一处，避免卡片、列表、详情各算一套 */
function albumUiState(al) {
  const st = (al && al.state) || "";
  const stats = (al && al.stats) || {};
  const matched = !(st === "none" || st === "review");
  const missing = Number(stats.missing || 0);
  const issues = Number(stats.issues || 0);
  const tracks = Number(stats.tracks || 0);
  const tracksTotal = Number((al && al.tracks_total) || 0);
  const diff = !!(al && al.manual && tracksTotal > 0 && tracks !== tracksTotal);
  // 曲目明细是打开专辑时才拉的：没拉过时用 -1 表示「还没算」，卡片上改显示问题数，
  // 真正点「修复」时再补拉（见 fixAlbum）。
  const loaded = !!(al && Array.isArray(al.tracks));
  const fixable = loaded ? al.tracks.filter(t => MLD.actions.localActionsFor(t).length).length : -1;
  return { matched, missing, issues, tracks, diff, fixable };
}

function albumCardActions(al) {
  const view = `<button data-act="view" data-album="${al.id}" title="${tr("打开专辑详情")}">${tr("查看专辑")}</button>`;
  if (!MLD.actions.albumIsMatched(al)) {
    return view
      + `<button data-act="match" data-album="${al.id}" class="primary" title="${tr("只建立平台专辑映射，不下载歌词")}">${tr("匹配专辑")}</button>`
      + `<button data-act="dl" data-album="${al.id}" title="${tr("先选平台专辑（元数据），再进入歌词预览；确认后才写盘")}">${tr("下载歌词")}</button>`
      + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
  }
  return view
    + `<button data-act="dl" data-album="${al.id}" class="primary" title="${tr("按整张专辑生成补缺与差异预览，确认后才写盘")}">${tr("下载歌词")}</button>`
    + `<button data-act="verify" data-album="${al.id}" title="${tr("只读核对，不改歌词")}">${tr("核对")}</button>`
    + `<button data-act="tag" data-album="${al.id}" title="${tr("写专辑/演唱者标签并嵌入封面；不改歌词")}">${tr("刮削标签")}</button>`;
}

function selectedIssueCodes(kind) {
  const ids = selectedTrackIds();
  const out = new Set();
  ids.forEach(id => {
    const t = S.tracks[id];
    if (!t) return;
    (t.issues || []).forEach(i => {
      if (!i.code || i.code === "instrumental") return;
      // 纯提醒（无修复动作）不进批量修复候选，否则后端按 code 兜底会误改歌词抬头
      if (!i.fix || i.manual) return;
      // 缺歌词/无时间轴的修复动作是"下载歌词"，要走选平台+预览确认的下载流程，
      // 不能混进本地批量修复（本地修不了，提交过去只会报"没有对应动作"）。
      if (i.fix === "download_lyric") return;
      if (kind === "high" ? i.level === "high" : i.level !== "high") out.add(i.code);
    });
  });
  return Array.from(out);
}

// 选中曲目里"本地修不了、必须下载歌词"的：缺歌词(lyric_missing) / 有歌词但无时间轴(no_timeline)。
// 与 selectedIssueCodes 分开：那边的 codes 只给本地修复，这些交给下载任务。
function selectedDownloadTrackIds() {
  const out = new Set();
  selectedTrackIds().forEach(id => {
    const t = S.tracks[id];
    if (!t || t.instrumental) return;
    (t.issues || []).forEach(i => {
      if (i.fix === "download_lyric" && !i.manual) out.add(id);
    });
  });
  return Array.from(out);
}

// 修复按钮的"顺手下载"：只开 download，其余阶段全关；自动匹配平台专辑，
// 不弹选版本/预览确认。后端下载分支自带纯音乐/锁定歌词跳过 + 下载前二次确认，
// 不会覆盖已校对歌词。与本地修复任务互不互斥，两个任务条并行推进。
async function autoDownloadForFix(ids) {
  const body = MLD.actions.withDryRun({
    ids,
    download: true,
    local_fix: false,
    tag_fix: false,
    instrumental: false,
    album_match: true,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    title: tr("补歌词（{n} 首：缺歌词/无时间轴）", { n: ids.length }),
  });
  try {
    const job = await api("/api/auto", { method: "POST", body: JSON.stringify(body) });
    if (job && job.id) MLD.jobs.watchJob(job);
    return true;
  } catch (e) {
    // 已有下载任务在跑时后端返回 409：不算失败，提示用户稍后手动补。
    if (/已有.*任务|正在/.test(e.message || "")) {
      toast(tr("已有下载任务在进行；这批缺歌词/无时间轴曲目请用「下载歌词」按钮补"), "err");
    } else {
      toast(tr("自动补歌词失败：{error}", { error: (e.message || "") }), "err");
    }
    return false;
  }
}

async function batchFixSelected(kind) {
  const codes = selectedIssueCodes(kind);
  const dlIds = kind === "high" ? selectedDownloadTrackIds() : []; // 缺歌词/无时间轴都是 high
  if (!codes.length && !dlIds.length) {
    return toast(kind === "high" ? tr("所选曲目没有可修复的问题") : tr("所选曲目没有可修复的警告问题"), "err");
  }
  if (codes.length) {
    // 同一首既本地可修又需下载（如编码乱码+无时间轴）时排除出本地修复：
    // 下载任务会写整份带时间轴的 UTF-8 歌词，顺带解决编码问题；两个任务并行
    // 写同一 .lrc 时，本地的 ActConvertEncoding 读旧内容写回会覆盖掉新歌词。
    const localIds = dlIds.length ? selectedTrackIds().filter(id => !dlIds.includes(id)) : undefined;
    if (!localIds || localIds.length) await MLD.actions.batchFixTracks(codes, localIds);
  }
  if (dlIds.length) await autoDownloadForFix(dlIds);
}

/* 多张专辑不复制详情页那排按钮：只生成一张逐张处理的计划 */
function openAlbumPlan(ids, overwrite, mode) {
  const wantDownload = mode === "download";
  const list = ids.map(id => MLD.actions.albumById(id)).filter(Boolean);
  if (!list.length) return toast(tr("先勾选专辑"), "err");
  if (list.length === 1) {
    const al = list[0];
    if (!MLD.actions.albumIsMatched(al)) {
      // 从「下载歌词」进来：先选平台专辑（元数据），选完直接进歌词预览。
      // 从「整理所选」进来：只匹配，不下载。
      return MLD.actions.openVersions(al.id, wantDownload ? {} : { matchOnly: true });
    }
    return MLD.actions.previewAlbumDownload(al.id, { forceAll: !!overwrite });
  }
  const rows = list.map(al => {
    const ui = albumUiState(al);
    let act = "verify", label = tr("核对歌词"), hint = tr("歌词完整，只读核对");
    if (!ui.matched) {
      act = wantDownload ? "download" : "match";
      label = wantDownload ? tr("下载歌词") : tr("匹配这张");
      hint = wantDownload ? tr("先选平台专辑（元数据），再进入歌词预览") : tr("只建立平台身份");
    } else if (ui.missing) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览补缺 {n} 首", { n: ui.missing }); hint = tr("缺 {n} 首", { n: ui.missing });
    } else if (ui.fixable > 0 || (ui.fixable < 0 && ui.issues > 0)) {
      act = wantDownload ? "preview" : "fix";
      label = wantDownload ? tr("下载歌词") : (ui.fixable > 0 ? tr("修复 {n} 首", { n: ui.fixable }) : tr("本地问题 {n} 处", { n: ui.issues }));
      hint = tr("{n} 处本地问题", { n: ui.issues });
    } else if (ui.diff) {
      act = "preview"; label = wantDownload ? tr("下载歌词") : tr("预览对比"); hint = tr("平台曲目数与本地不同");
    } else if (wantDownload) {
      act = "preview"; label = tr("下载歌词"); hint = tr("按整张专辑预览，已有且差异不大的歌词保留");
    }
    return `<div class="job-row" style="align-items:flex-start;gap:12px">
      <div style="flex:1;min-width:0">
        <div class="jr-title" style="white-space:normal;font-weight:600">${esc(al.name || al.dir_name || tr("未命名专辑"))}</div>
        <div class="jr-stage" style="white-space:normal;color:var(--muted)">${esc(al.artist || "")} · ${tr("{n} 首", { n: ui.tracks })} · ${esc(hint)}</div>
      </div>
      <button class="btn small ghost" data-plan-act="${act}" data-plan-id="${al.id}">${label}</button>
    </div>`;
  }).join("");
  MLD.ui.showModal(wantDownload ? tr("下载所选专辑歌词") : (overwrite ? tr("重新整理所选专辑") : tr("整理所选专辑")),
    wantDownload ? tr("逐张进入歌词预览；未匹配先选平台专辑，确认后才写盘") : tr("先看计划，再逐张处理；这里不会一次写盘"), `
    <div class="hint" style="margin-bottom:10px">${tr("共 {n} 张。点每张专辑的按钮进入对应的预览或修复；写盘仍然要再确认。", { n: list.length })}</div>
    <div class="job-list" style="max-height:52vh;display:flex">${rows}</div>`);
  $$("#modalBody [data-plan-act]").forEach(b => b.addEventListener("click", () => {
    const id = b.getAttribute("data-plan-id");
    const act = b.getAttribute("data-plan-act");
    MLD.ui.hideModal();
    if (act === "download") {
      const al = MLD.actions.albumById(id);
      if (al && !MLD.actions.albumIsMatched(al)) MLD.actions.openVersions(id, {});
      else MLD.actions.previewAlbumDownload(id, { forceAll: !!overwrite });
    }
    else if (act === "match") MLD.actions.autoMatchAlbum(MLD.actions.albumById(id));
    else if (act === "fix") MLD.actions.fixAlbum(MLD.actions.albumById(id));
    else if (act === "verify") MLD.actions.verifyContent([id]);
    else MLD.actions.previewAlbumDownload(id, { forceAll: !!overwrite });
  }));
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { selectedTrackIds, albumUiState, albumCardActions, selectedIssueCodes, selectedDownloadTrackIds, autoDownloadForFix, batchFixSelected, openAlbumPlan });
})(window.MLD = window.MLD || {});
