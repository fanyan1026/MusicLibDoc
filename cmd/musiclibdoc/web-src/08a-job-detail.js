(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, API_BASE } = MLD.core;
const { tr, trServer, trFixDetails, trJobResult, trApiItem, trJobTitle, trJobMessage, trAction, trJobLog } = MLD.i18n;

const { jobPct, JOB_FINAL, syncJobClose } = MLD.jobs;

function renderJob(j) {
  S.job = j;
  const busy = j.status === "running" || j.status === "cancelling";
  const queued = j.status === "queued";
  const pct = jobPct(j);
  const indeterminate = busy && !j.total;
  $("#jobTitle").innerHTML = `${busy || queued ? '<span class="spin"></span>' : ""}${esc(trJobTitle(j) || "")}`;
  const stageMap = { done: tr("已完成"), error: tr("失败"), cancelled: tr("已取消"), cancelling: tr("正在取消…"), queued: tr("排队中") };
  $("#jobStage").textContent = stageMap[j.status] || tr(j.stage || "");
  const elapsed = Number(j.elapsed) || 0;
  let count = j.total ? `${j.progress}/${j.total} · ${pct}% · ${elapsed}s` : `${elapsed}s`;
  if (queued && j.queue_pos) count += tr(" · 前面还有 {n} 个任务", { n: j.queue_pos - 1 });
  $("#jobCount").textContent = count;
  $("#jobBar").classList.toggle("indeterminate", indeterminate);
  $("#jobBar").style.width = indeterminate ? "" : (queued ? 0 : pct) + "%";
  $("#jobMsg").textContent = trJobMessage(j);
  const cancelBtn = $("#jobCancel");
  cancelBtn.style.display = (busy || queued) ? "" : "none";
  cancelBtn.disabled = j.status === "cancelling";
  $("#jobLog").innerHTML = (j.logs || []).map(l =>
    `<div class="l-${esc(l.l)}">${esc(l.t)} ${esc(trJobLog(l))}</div>`).join("");
  const sum = j.summary || {};
  const finished = JOB_FINAL.includes(j.status);
  const bits = [];
  if (j.kind === "scan" || sum.reused != null) {
    if (sum.reused != null) bits.push(tr("复用 {n}", { n: sum.reused }));
    if (sum.checked != null) bits.push(tr("重检 {n}", { n: sum.checked }));
    if (sum.added != null) bits.push(tr("新增 {n}", { n: sum.added }));
    if (sum.removed) bits.push(tr("移除 {n}", { n: sum.removed }));
    if (sum.instrumental) bits.push(tr("纯音乐 {n}", { n: sum.instrumental }));
    if (sum.cover_failed) bits.push(tr("封面落盘失败 {n}", { n: sum.cover_failed }));
    if (sum.skipped_count) bits.push(tr("目录读取失败 {n}", { n: sum.skipped_count }));
    if (sum.full) bits.push(tr("全量模式"));
  }
  if (j.kind === "verify") {
    const thisRun = sum.this_run != null ? sum.this_run :
      ((sum.ok || 0) + (sum.warn || 0) + (sum.wrong || 0) + (sum.unknown || 0));
    if (thisRun) bits.push(tr("本次比对 {n}", { n: thisRun }));
    if (sum.ok) bits.push(tr("相似 {n}", { n: sum.ok }));
    if (sum.warn) bits.push(tr("偏低 {n}", { n: sum.warn }));
    if (sum.wrong) bits.push(tr("疑似错配 {n}", { n: sum.wrong }));
    if (sum.unknown) bits.push(tr("未核对 {n}", { n: sum.unknown }));
    // skipped 在 verify 里是「沿用上次」的数量（number），在其它任务里是明细数组。
    // 同一字段两种语义，渲染必须按类型分支；新任务请下发 skipped_count /
    // skipped_items，这里优先读新键，旧任务按类型兜底。
    const skippedCount = sum.skipped_count != null ? Number(sum.skipped_count) :
      (typeof sum.skipped === "number" ? sum.skipped : 0);
    if (skippedCount > 0) bits.push(tr("沿用上次 {n}", { n: skippedCount }));
    if (sum.count != null) bits.push(tr("共 {n} 条", { n: sum.count }));
    if (sum.workers) bits.push(tr("{n} 线程", { n: sum.workers }));
  }
  if (sum.doubt_count) bits.push(tr("时间轴存疑 {n}", { n: sum.doubt_count }));
  if (sum.aligned) bits.push(tr("整张对齐 {n}", { n: sum.aligned }));
  // 扫描类任务用 warning 下发「未发现音频文件 / 旧记录已保留」这类必须让
  // 用户看到的信息；以前只写进日志，任务条显示「0 首」看不出异常。
  if (sum.warning) bits.push(trServer(String(sum.warning)));
  if (finished && sum.dry_run) bits.push(tr("仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）"));
  const rows = [];
  // 结果行详情带 reason_code 时按码本地化（新任务），旧数据继续回退中文原文。
  const appliedDetail = a => a.reason_code
    ? trApiItem({ error_code: a.reason_code, error_params: a.reason_params, error: a.detail || a.details })
    : trFixDetails(a.detail || a.details || (a.source ? tr("{source} · {score} 分", { source: a.source, score: a.score }) : ""));
  (sum.applied || []).slice(0, 80).forEach(a => rows.push(`<tr><td>${esc(a.action_code ? trAction(a.action_code, a.label || a.action || tr("修复")) : trServer(a.label || a.action || tr("修复")))}</td><td>${esc(a.name)}</td><td>${esc(appliedDetail(a))}</td></tr>`));
  (sum.failed || []).forEach(a => rows.push(`<tr><td style="color:var(--red)">${tr("失败")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const skippedRows = Array.isArray(sum.skipped_items) ? sum.skipped_items :
    (Array.isArray(sum.skipped) ? sum.skipped : []);
  skippedRows.slice(0, 30).forEach(a => rows.push(`<tr><td style="color:var(--amber)">${a.verdict === "doubt" ? tr("存疑") : tr("跳过")}</td><td>${esc(a.name || a.id)}</td><td>${esc(trJobResult(a))}</td></tr>`));
  const hasRows = rows.length > 0;
  const skippedDirs = (j.kind === "scan" || j.kind === "watchscan" || sum.reused != null) &&
    Array.isArray(sum.skipped_dirs) ? sum.skipped_dirs : [];
  const skippedDirsTotal = Number(sum.skipped_dirs_total || skippedDirs.length);
  // 完整目录清单放在折叠块里，不塞进表格逐行渲染；summary 只带前 200 条，
  // 被截断的部分只能从 /api/scan/skipped 下载（和目录体检的下载入口一致）。
  const skippedDirsLink = skippedDirsTotal > skippedDirs.length ?
    ` <a href="${API_BASE}/api/scan/skipped?job_id=${encodeURIComponent(j.id)}" download>${tr("下载完整清单")}</a>` : "";
  const skippedDirsSuffix = skippedDirsTotal > skippedDirs.length
    ? tr("，仅显示前 {n} 个", { n: skippedDirs.length })
    : tr("，点击展开完整清单");
  const skippedDirsBlock = skippedDirs.length ?
    `<details style="margin-top:8px"><summary>${tr("读取失败目录（共 {n} 个{suffix}）", { n: skippedDirsTotal, suffix: skippedDirsSuffix })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(skippedDirs.join("\n"))}</pre>${skippedDirsLink}</details>` : "";
  // 可疑空根：上次有曲目、本次整根 0 首。旧记录被保留，必须让用户知道
  // 「页面显示 0 首」不等于「曲库已被清空」。
  const emptyRoots = Array.isArray(sum.empty_roots) ? sum.empty_roots : [];
  const emptyRootsBlock = emptyRoots.length ?
    `<details style="margin-top:8px"><summary style="color:var(--amber)">${tr("可疑空根（共 {n} 个，旧记录已保留）", { n: emptyRoots.length })}</summary><pre style="white-space:pre-wrap;word-break:break-all">${esc(emptyRoots.join("\n"))}</pre></details>` : "";
  if (finished && (hasRows || bits.length || skippedDirsBlock || emptyRootsBlock)) {
    $("#jobResult").classList.remove("hidden");
    $("#jobResult").innerHTML =
      (bits.length ? `<div class="muted" style="font-size:12px;margin-bottom:6px">${bits.join(" · ")}</div>` : "") +
      (hasRows ? `<table><thead><tr><th>${tr("动作")}</th><th>${tr("曲目")}</th><th>${tr("结果")}</th></tr></thead><tbody>${rows.join("")}</tbody></table>` : "") +
      skippedDirsBlock + emptyRootsBlock;
  } else {
    $("#jobResult").classList.add("hidden");
    $("#jobResult").innerHTML = "";
  }
  if (S.jobDetailOpen) MLD.jobs.renderJobDetail(j);
  syncJobClose();
  MLD.actions.syncJobbarSpace();
}

/* 任务条：标题/阶段/进度/日志/结果汇总。 */
Object.assign(MLD.jobs, { renderJob });
})(window.MLD = window.MLD || {});
