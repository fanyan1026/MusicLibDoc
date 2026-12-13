(function (MLD) {
const { $$, $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;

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

/* 下载预览：逐行对比、曲目勾选、执行下载。 */
Object.assign(MLD.actions, {
  compareLyricLinesHTML, pvTrackMeta, pvTrackPickable, renderDownloadPreview,
});
})(window.MLD = window.MLD || {});
