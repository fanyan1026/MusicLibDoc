(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;

function albumById(id) {
  return (S.lib.albums || []).find(a => a.id === id) || null;
}

function albumIsMatched(al) {
  if (!al) return false;
  const st = al.state || "";
  return st === "auto" || st === "auto_version";
}

function albumPlatformLabel(al) {
  const s = (al && (al.name_source || al.source)) || "";
  return { qq: tr("QQ音乐"), netease: tr("网易云") }[s] || s || tr("平台");
}

// 自动匹配专辑是长任务：后端每到一张专辑就往任务快照里追加 live_items，
// 这里把命中的专辑就地补到本地曲库并重绘当前列表。全程不弹 toast，
// 也不整库重新拉取，避免打断滚动、勾选和正在编辑的输入。
function applyLiveAlbumMatch(it) {
  const al = albumById(it && it.album_id);
  if (!al) return false;
  if (it.name) al.name = it.name;
  al.state = it.state || "auto";
  al.suggest = "";
  al.name_source = it.source || "";
  al.platform_id = it.platform_id || "";
  al.manual = !!it.manual;
  al.ambiguous = !!it.ambiguous;
  al.year = Number(it.year) || 0;
  al.tracks_total = Number(it.tracks_total) || 0;
  al.songs_total = Number(it.songs_total) || 0;
  al.version_count = Number(it.version_count) || 0;
  al.version_diff = Number(it.version_diff) || 0;
  return true;
}

function applyLiveResolveItems(j, w) {
  if (!j || !Array.isArray(j.live_items) || !j.live_items.length) return false;
  let changed = false;
  j.live_items.forEach(it => {
    const id = it && it.album_id;
    if (!id || w.liveSeen.has(id)) return;
    w.liveSeen.add(id);
    if (applyLiveAlbumMatch(it)) changed = true;
  });
  return changed;
}

function renderMainKeepScroll() {
  const view = $("#mainView");
  const top = view ? view.scrollTop : 0;
  MLD.main.renderMain();
  if (view) view.scrollTop = top;
}

function autoMatchAlbum(al) {
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  if (albumIsMatched(al)) {
    return toast(tr("已匹配{platform} · {name}{songs}", {
      platform: albumPlatformLabel(al), name: al.name || "",
      songs: al.songs_total ? tr(" · 平台 {n} 首", { n: al.songs_total }) : "",
    }));
  }
  MLD.actions.resolveAlbums([al.id], true);
}

function downloadAlbumFlow(albumId, opts) {
  const q = opts || {};
  const al = albumById(albumId);
  if (!al) return toast(tr("专辑不在当前曲库"), "err");
  // 未匹配：直接进版本列表，选完后直接进下载对比，不再多弹一层确认。
  if (!albumIsMatched(al)) return MLD.actions.openVersions(albumId, {});
  return previewAlbumDownload(albumId, q);
}

// 预览失败不能只剩一句错误：保留重试和改选版本，用户不用关掉弹窗重走一遍。
function showPreviewError(title, albumId, q, msg) {
  MLD.ui.showModal(title, tr("预览失败"), `<div class="empty">${esc(msg)}</div>
    <div class="cand-foot">
      <button class="btn small primary" id="pvRetry">${tr("重试预览")}</button>
      <button class="btn small ghost" id="pvVersions">${tr("改选专辑版本")}</button>
    </div>`);
  const retry = $("#pvRetry");
  if (retry) retry.addEventListener("click", () => previewAlbumDownload(albumId, q));
  const vers = $("#pvVersions");
  if (vers) vers.addEventListener("click", () => MLD.actions.openVersions(albumId, {}));
}

async function previewAlbumDownload(albumId, opts) {
  const q = opts || {};
  const title = q.forceAll ? tr("重新下载整张专辑歌词") : tr("下载整张专辑歌词");
  const request = MLD.ui.showModal(title, tr("正在比对本地歌词和平台候选…"),
            `<div class="empty"><span class="spin"></span>${tr("检索平台歌词，逐首生成差异，不会写盘…")}</div>`);
  try {
    // 整张预览改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await MLD.actions.runQueryJob(api("/api/album/download/preview", {
      method: "POST",
      body: JSON.stringify({ album_id: albumId, force_all: !!q.forceAll }),
    }), tr("生成整张专辑预览"), request);
    if (!MLD.ui.isCurrentModalRequest(request)) return;
    if (d.__error__) {
      showPreviewError(title, albumId, q, d.__error__);
      return;
    }
    if (!d.matched) return MLD.actions.openVersions(albumId, {});
    renderDownloadPreview(d, q);
  } catch (e) {
    if (!MLD.ui.isCurrentModalRequest(request)) return;
    showPreviewError(title, albumId, q, e.message);
  }
}

function compareLyricLinesHTML(text, opts) {
  const q = opts || {};
  const raw = String(text || "").split(/\r?\n/).filter(s => s.trim() !== "");
  const timed = raw.some(s => /^\[\d{1,3}:\d{2}/.test(s.trim()));
  const rows = raw.map((line, i) => {
    line = line.trim();
    let time = "";
    let body = line;
    const m = line.match(/^\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\](.*)$/);
    if (m) {
      const frac = (m[3] || "00").padEnd(3, "0").slice(0, 3);
      time = `${String(m[1]).padStart(2, "0")}:${m[2]}.${frac}`;
      body = m[4].trim();
    }
    if (!timed) time = `#${String(i + 1).padStart(2, "0")}`;
    return `<div class="compare-line"><span class="cl-time${timed ? "" : " no"}">${esc(time)}</span><span class="cl-text">${esc(body)}</span></div>`;
  }).join("");
  return `<div class="compare-lines">${rows || `<div class="compare-line"><span class="cl-text">${esc(q.empty || tr("没有内容"))}</span></div>`}</div>`;
}

function pvTrackMeta(it) {
  const a = it.action || "";
  if (a === "download") return { label: tr("缺歌词"), cls: "ok" };
  if (a === "cover") {
    if (it.diff && it.diff.upgrade) return { label: tr("补时间轴"), cls: "warn" };
    return { label: tr("差异大"), cls: "bad" };
  }
  if (a === "skip") return { label: tr("差异小"), cls: "skip" };
  if (a === "locked") return { label: tr("锁定"), cls: "locked" };
  if (a === "no_candidate") return { label: tr("无候选"), cls: "none" };
  if (a === "no_slot") return { label: tr("无槽位"), cls: "none" };
  if (a === "instrumental") return { label: tr("纯音乐"), cls: "none" };
  return { label: a || tr("未知"), cls: "none" };
}

function pvTrackPickable(it) {
  return ["download", "cover", "skip"].includes(it.action);
}

function renderDownloadPreview(d, opts) {
  const q = opts || {};
  const items = Array.isArray(d.items) ? d.items : [];
  const counts = d.counts || {};
  const coverable = items.filter(it => it.action === "cover").length;
  const locked = items.filter(it => it.action === "locked").length;
  const similarSkip = items.filter(it => it.action === "skip" && it.diff).length;
  const noCand = items.filter(it => it.action === "no_candidate" || it.action === "no_slot").length;
  // 只把真正要写盘的曲目列出来：缺歌词、差异大待确认；差异不大/锁定/无候选不占列表。
  const actionable = items.filter(it => it.action === "download" || it.action === "cover");
  const pct = v => `${Math.round((Number(v) || 0) * 100)}%`;
  const rows = actionable.map((it, i) => {
    const local = it.local || {};
    const cand = it.candidate || null;
    const diff = it.diff || null;
    const checked = it.action === "download" || (q.forceAll && it.action === "cover");
    const cb = `<input type="checkbox" data-pv-id="${esc(it.id)}"${checked ? " checked" : ""} aria-label="${tr("下载 {name}", { name: esc(it.name || "") })}">`;
    const isCover = it.action === "cover";
    const upgradeAxis = isCover && diff && diff.upgrade;
    const badge = isCover ? (upgradeAxis ? tr("补时间轴") : tr("差异大")) : tr("缺歌词");
    const badgeCls = isCover ? (upgradeAxis ? "warn" : "bad") : "ok";
    const localMeta = it.status === "missing"
      ? tr("本地暂无 .lrc")
      : tr("本地 {n} 行{cover}{untimed}", {
          n: local.lines || 0,
          cover: local.coverage != null ? tr(" · 覆盖 {pct}", { pct: pct(local.coverage) }) : "",
          untimed: Number(local.coverage || 0) <= 0.01 ? tr(" · 无时间轴") : "",
        });
    const candMeta = cand
      ? tr("{source} · {score} 分 · {lines} 行 · 覆盖 {pct}", {
          source: esc(cand.source || tr("平台")), score: Number(cand.score || 0).toFixed(1),
          lines: cand.lines || 0, pct: pct(cand.coverage),
        })
      : tr("平台没有可用候选");
    let diffText = esc(it.reason || "");
    if (diff) {
      const sign = diff.line_delta > 0 ? "+" : "";
      diffText = tr("相似度 {sim} · 行数差 {delta} · 时间轴覆盖 {before} → {after}", {
        sim: pct(diff.sim), delta: sign + diff.line_delta,
        before: pct(diff.coverage_before), after: pct(diff.coverage_after),
      });
      if (diff.upgrade) diffText += tr(" · 正文基本一致，候选可补时间轴");
    }
    return `<div class="preview-row" data-pv-row="${i}">
      <div class="preview-row-head">
        <div class="sr-check">${cb}</div>
        <div class="preview-head-main">
          <div class="preview-name">${esc(it.name || "")}</div>
          <div class="preview-path">${esc(it.path || "")}</div>
        </div>
        <span class="pv-badge ${badgeCls}">${badge}</span>
      </div>
      <div class="pv-diff ${badgeCls}">${diffText}</div>
      <div class="preview-compare">
        <section class="compare-side local">
          <div class="compare-head"><span class="compare-label">${tr("本地歌词")}</span><span class="compare-meta">${localMeta}</span></div>
          ${compareLyricLinesHTML(local.text, { empty: tr("本地没有 .lrc，将直接下载平台歌词") })}
        </section>
        <div class="compare-vs">VS</div>
        <section class="compare-side remote${isCover ? " diff" : ""}">
          <div class="compare-head"><span class="compare-label">${tr("平台候选")}</span><span class="compare-meta">${candMeta}</span></div>
          ${compareLyricLinesHTML((cand && cand.text) || it.reason, { empty: tr("没有可用候选") })}
        </section>
      </div>
    </div>`;
  }).join("");

  const trackRows = items.map((it, i) => {
    const meta = pvTrackMeta(it);
    const pickable = pvTrackPickable(it);
    const checked = pickable && (it.action === "download" || (q.forceAll && it.action === "cover"));
    return `<label class="track-pick${pickable ? "" : " disabled"}${checked ? " on" : ""}" data-track-row="${esc(it.id)}">
      <input type="checkbox" data-pv-track="${esc(it.id)}"${checked ? " checked" : ""}${pickable ? "" : " disabled"} aria-label="${esc(it.name || "")}">
      <span class="tp-index">${String(i + 1).padStart(2, "0")}</span>
      <span class="tp-name" title="${esc(it.name || "")}">${esc(it.name || "")}</span>
      <span class="tp-badge ${meta.cls}">${meta.label}</span>
    </label>`;
  }).join("");

  const summary = tr("平台 {platform} · 缺歌词 {missing} · 差异大待确认 {coverable} · 差异不大跳过 {similar} · 锁定 {locked} · 无候选 {noCand}", {
    platform: esc((d.platform && (d.platform.source + " · " + d.platform.name)) || ""),
    missing: counts.missing || 0, coverable, similar: similarSkip, locked, noCand,
  });
  const title = q.forceAll ? tr("重新下载整张专辑歌词") : tr("下载整张专辑歌词");
  const hint = q.forceAll
    ? tr("重新下载整张：左侧列出整张专辑曲目并默认勾选可下载项；perfect / manual 仍锁定，不会被覆盖。")
    : tr("左侧是整张专辑曲目，勾选决定这次写入哪几首；右侧只展开缺歌词和差异大的对比。perfect / manual 已锁定。");
  MLD.ui.showModal(title, `${d.album_name || ""}${d.artist ? " · " + d.artist : ""}`, `
    <div class="hint" style="margin-bottom:8px">${summary}</div>
    <div class="hint" style="margin-bottom:10px">${hint}</div>
    <div class="album-download-layout">
      <aside class="album-track-panel">
        <div class="atp-head">
          <label class="atp-all"><input type="checkbox" data-pv-master> ${tr("全选")}</label>
          <span class="atp-count" id="pvPickCount">${tr("已选 0 / {n}", { n: items.length })}</span>
        </div>
        <div class="atp-list">${trackRows || `<div class="empty">${tr("专辑没有曲目")}</div>`}</div>
      </aside>
      <div class="preview-list">${rows || `<div class="empty">${tr("没有需要展开对比的曲目")}</div>`}</div>
    </div>`,
    `<div class="tool-actions">
      <button class="btn small primary-ghost" data-pv="run">${tr("执行下载")}</button>
      <button class="btn small ghost" data-pv="cancel">${tr("取消")}</button>
      <span class="hint" id="pvCount"></span>
    </div>`);

  const trackBoxes = () => $$("#modalBody [data-pv-track]").filter(cb => !cb.disabled);
  const selIds = () => trackBoxes().filter(cb => cb.checked).map(cb => cb.getAttribute("data-pv-track"));
  const pickableCount = items.filter(pvTrackPickable).length;
  const refresh = () => {
    const sel = selIds();
    const selSet = new Set(sel);
    $$("#modalBody [data-pv-id]").forEach(cb => {
      cb.checked = selSet.has(cb.getAttribute("data-pv-id"));
    });
    $$("#modalBody .track-pick").forEach(row => {
      const box = row.querySelector("[data-pv-track]");
      row.classList.toggle("on", !!(box && box.checked));
    });
    const master = $("#modalBody [data-pv-master]");
    if (master) {
      master.checked = pickableCount > 0 && sel.length === pickableCount;
      master.indeterminate = sel.length > 0 && sel.length < pickableCount;
    }
    const btn = $("#modalFoot [data-pv='run']");
    if (btn) btn.textContent = sel.length ? tr("执行下载 · {n} 首", { n: sel.length }) : tr("执行下载");
    const cnt = $("#pvCount");
    if (cnt) cnt.textContent = tr("共 {total} 首 · 可下载 {pickable} 首 · 已选 {sel} 首", { total: items.length, pickable: pickableCount, sel: sel.length });
    const pickCnt = $("#pvPickCount");
    if (pickCnt) pickCnt.textContent = tr("已选 {sel} / {total}", { sel: sel.length, total: items.length });
  };
  $$("#modalBody [data-pv-track]").forEach(cb => cb.addEventListener("change", refresh));
  $$("#modalBody [data-pv-id]").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-pv-id");
    const peer = $$("#modalBody [data-pv-track]").find(x => x.getAttribute("data-pv-track") === id);
    if (peer) peer.checked = cb.checked;
    refresh();
  }));
  const master = $("#modalBody [data-pv-master]");
  if (master) master.addEventListener("change", () => {
    trackBoxes().forEach(cb => { cb.checked = master.checked; });
    refresh();
  });
  refresh();

  $$("#modalFoot [data-pv]").forEach(b => b.addEventListener("click", async () => {
    const act = b.getAttribute("data-pv");
    if (act === "cancel") return MLD.ui.hideModal();
    const sel = selIds();
    if (!sel.length) return toast(tr("先勾选要下载的曲目"));
    const selSet = new Set(sel);
    const overwrites = items.filter(it => selSet.has(it.id) && it.status !== "missing").map(it => it.id);
    const body = MLD.actions.withDryRun({
      ids: sel,
      mode: "selected",
      overwrite_ids: overwrites,
    });
    MLD.ui.hideModal();
    await MLD.actions.startJob(api("/api/download", { method: "POST", body: JSON.stringify(body) }),
      tr("下载歌词（{n} 首）", { n: sel.length }));
  }));
}

async function downloadAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  // 批量下载不再逐张弹计划窗：直接进后台任务。
  // 未匹配的专辑先走平台专辑匹配（元数据），已匹配的直接按现有平台专辑补缺/补时间轴。
  const needMatch = ids.some(id => {
    const al = albumById(id);
    return al && !albumIsMatched(al);
  });
  const body = MLD.actions.withDryRun({
    local_fix: false,
    download: true,
    tag_fix: false,
    album_match: needMatch,
    instrumental: false,
    fill_meta: true,
    zh: S.zhMode || "off",
    bi: S.bi || "std",
    album_ids: ids,
    title: tr("下载歌词（{n} 张专辑）", { n: ids.length }),
  });
  await MLD.actions.startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }),
    tr("下载歌词（{n} 张专辑）", { n: ids.length }));
}

async function downloadTracks(ids) {
  if (!ids.length) return toast(tr("先勾选或全选缺歌词的曲目"), "err");
  // 缺歌词页不直接写盘：先按专辑归组，走“匹配专辑 → 预览补缺”的计划。
  const albumIds = [];
  ids.forEach(id => {
    const t = S.tracks[id];
    if (t && t.album_id && !albumIds.includes(t.album_id)) albumIds.push(t.album_id);
  });
  if (!albumIds.length) return toast(tr("这些曲目没有所属专辑信息"), "err");
  MLD.main.openAlbumPlan(albumIds, false, "download");
}

async function fixAlbum(al) {
  if (!al) return;
  if (al.id) await MLD.library.ensureAlbumTracks(al.id);
  if (!Array.isArray(al.tracks)) {
    return toast(tr("读取这张专辑的曲目失败：{error}，请刷新后重试", { error: al.tracksError || tr("未知原因") }), "err");
  }
  const ids = [];
  (al.tracks || []).forEach(t => {
    if (MLD.actions.localActionsFor(t).length) ids.push(t.id);
  });
  if (!ids.length) return toast(tr("这张专辑没有可本地修复的问题"));
  await MLD.actions.startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(MLD.actions.withDryRun({ ids }))
  }), tr("修复本专辑"));
}

async function fixTracks(ids) {
  const tracks = ids.map(id => S.tracks[id]).filter(Boolean);
  if (!tracks.some(t => MLD.actions.localActionsFor(t).length)) return toast(tr("该曲目没有可本地修复的问题"));
  await MLD.actions.startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(MLD.actions.withDryRun({ ids })),
  }), tr("修复"));
}

async function fixTrackCode(id, code) {
  // 行内「修复标签 / 整理双语」只修当前这一种问题，不顺手把同曲其它问题一起改。
  if (!code) return fixTracks([id]);
  await MLD.actions.quickFix(code, [], { zh: S.zhMode }, [id]);
}

async function renameAudioTrack(id) {
  if (!S.config.rename_audio_with_lrc) {
    return toast(tr("请先在设置里开启「允许重命名音频文件」"), "err");
  }
  await MLD.actions.startJob(api("/api/fix", {
    method: "POST",
    body: JSON.stringify(MLD.actions.withDryRun({ ids: [id], actions: ["rename_audio"] })),
  }), tr("重命名音频"), () => MLD.settings.refreshData());
}

/* ---------------- 重命名预览 ---------------- */
/* ---------------- 候选弹窗 ---------------- */
/* 弹窗只认「关闭」按钮：背景/窗口里的任何点击都不关，避免候选看到一半、编辑的字还没保存就消失。
   Esc 保留为键盘快捷关闭（通知详情 → 弹窗 → 设置抽屉 依次关）。 */
// 弹窗 request -> 它启动的后台查询任务 id；关闭弹窗时一并取消，避免任务条一直转。
const modalJobs = new Map();

function trackModalJob(request, jobId) {
  if (!request || !jobId) return;
  let set = modalJobs.get(request);
  if (!set) { set = new Set(); modalJobs.set(request, set); }
  set.add(jobId);
}

async function cancelModalJobs(request) {
  const set = modalJobs.get(request);
  if (!set || !set.size) return;
  modalJobs.delete(request);
  for (const id of set) {
    try {
      await api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id }) });
    } catch (e) { /* 任务可能已自然结束，忽略 */ }
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { albumById, albumIsMatched, albumPlatformLabel, applyLiveAlbumMatch, applyLiveResolveItems, renderMainKeepScroll, autoMatchAlbum, downloadAlbumFlow, showPreviewError, previewAlbumDownload, compareLyricLinesHTML, pvTrackMeta, pvTrackPickable, renderDownloadPreview, downloadAlbums, downloadTracks, fixAlbum, fixTracks, fixTrackCode, renameAudioTrack, trackModalJob, cancelModalJobs });
})(window.MLD = window.MLD || {});
