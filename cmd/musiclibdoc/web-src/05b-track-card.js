(function (MLD) {
const S = MLD.state;
const { esc } = MLD.core;
const { tr, trServer, trIssueLabel, trLyricReview } = MLD.i18n;

function trackFixLabel(t) {
  const issue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || {};
  const byAction = {
    rename_lrc: tr("重命名歌词"),
    adopt_named_lrc: tr("改用同名歌词"),
    rename_audio: tr("重命名音频"),
    fix_lrc_meta: tr("补齐抬头"),
    fix_tags: tr("修复标签"),
    merge_bilingual: tr("整理双语"),
    convert_encoding: tr("修复编码"),
    repair_timeline: tr("修复时间轴"),
    adopt_lrc: tr("配对歌词"),
    to_simplified: tr("转简体"),
    to_traditional: tr("转繁体"),
  };
  const byCode = {
    tag_mismatch: tr("修复标签"),
    lrc_no_title: tr("补齐抬头"),
    bilingual_unmerged: tr("整理双语"),
    lyric_duplicated: tr("整理重复行"),
    encoding_bad: tr("修复编码"),
    timeline_invalid: tr("修复时间轴"),
    filename_mismatch: tr("重命名歌词"),
    lrc_orphan: tr("配对歌词"),
    traditional_text: tr("转简体"),
  };
  return byAction[issue.fix] || byCode[issue.code] || tr("修复此问题");
}

function trackActionPlan(t, opts) {
  const q = opts || {};
  const inst = !!(t.manual && t.manual.instrumental);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const hasInline = !!(t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch" || i.code === "inline_only"));
  const fixable = MLD.actions.hasFixable(t);
  const fixIssue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || null;
  const fixCode = fixIssue ? fixIssue.code : "";
  const needsReplace = (t.issues || []).some(i => i.code === "lrc_wrong" || i.fix === "replace_lyric");
  const compareBad = !!(t.compare && ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict));
  let primary;
  if (!hasLrc && !inst) primary = { act: "cand", label: tr("智能匹配"), title: tr("这首歌没有歌词，先检索候选") };
  else if (needsReplace) primary = { act: "cand", label: tr("智能匹配"), title: tr("当前歌词疑似错配，重新检索候选") };
  else if (fixable) primary = { act: "fix", label: trackFixLabel(t), title: tr("只按这首歌当前的问题做本地修复"), code: fixCode };
  else if (compareBad) primary = { act: "preview", label: tr("预览对比"), title: tr("查看本地歌词与平台差异") };
  else primary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  let secondary = null;
  if (hasLrc) {
    if (primary.act === "play") secondary = { act: "preview", label: tr("预览"), title: tr("查看当前 .lrc 内容") };
    else secondary = { act: "play", label: tr("试听核对"), title: tr("边听边核对歌词时间轴") };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled, code) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled, code: code || "" });
  };
  add("cand", tr("智能匹配"), tr("多源检索并评估歌词"));
  if (fixable) add("fix", tr("修复"), tr("按当前问题做本地修复"), false, fixCode);
  if (hasLrc) add("inwrite", tr("写入内嵌"), tr("把同名 .lrc 写入音频内嵌歌词，会先备份并确认"));
  if (hasInline) add("inexport", tr("导出 lrc"), tr("把音频内嵌歌词导出成同名 .lrc"));
  add("preview", tr("预览"), tr("查看当前 .lrc 内容"));
  add("edit", tr("编辑"), tr("编辑当前 .lrc 并保存"));
  add("play", tr("试听核对"), tr("边听边核对歌词时间轴"));
  add("inst", inst ? tr("取消纯音乐") : tr("标纯音乐"), inst ? tr("取消纯音乐标记") : tr("纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理"));
  add("perf", t.perfect ? tr("取消已处理") : tr("标已处理"), tr("歌词文件不变就不再处理这首歌"));
  if (t.notbilingual || (t.issues || []).some(i => i.code === "bilingual_unmerged")) {
    add(t.notbilingual ? "unnb" : "nb", t.notbilingual ? tr("取消非双语") : tr("不是双语"), tr("这首的中英同行不是译文，标记后不再报双语未整理"));
  }
  if (q.showAlbum && t.album_id) add("album", tr("查看专辑"), tr("打开这首歌所属的专辑"));
  if (S.config.rename_audio_with_lrc && t.tag_title) add("renaudio", tr("重命名音频"), tr("按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过"));
  add("meta", tr("编辑标签"), tr("只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目"));
  add("tag", tr("刮削标签"), tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词"));
  return { primary, secondary, more, hasLrc, inst, fixable };
}

function trackActionButtons(t, dataAttr, opts) {
  const plan = trackActionPlan(t, opts);
  const btn = (x, primary) =>
    `<button class="btn small ${primary ? "primary-ghost" : "ghost"}" ${dataAttr}="${x.act}" data-track="${esc(t.id)}"${x.code ? ` data-code="${esc(x.code)}"` : ""}${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`;
  const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
  return all.map((x, i) => btn(x, i === 0)).join("");
}

function albumTrackToolsHtml(t) {
  return trackActionButtons(t, "data-act", { showAlbum: false });
}

function albumTrackCardHtml(t, al) {
  const st = ({ bad: tr("严重"), warn: tr("警告"), ok: tr("正常") })[t.status] || esc(t.status || "");
  const meta = [];
  if (t.duration) meta.push(Number(t.duration).toFixed(0) + "s");
  if (t.title) meta.push(esc(t.title));
  if (t.artist_raw && t.artist_raw !== al.artist) meta.push(tr("艺人 {name}", { name: esc(t.artist_raw) }));
  if (t.compare && t.compare.verdict) {
    const verdict = {
      same: tr("与平台一致"), local_better: tr("本地更优"), remote_better: tr("平台更优"),
      text_wrong: tr("正文不符"), doubt: tr("存疑"), axis_ok: tr("时间轴达标"), axis_short: tr("时间轴偏短")
    }[t.compare.verdict] || t.compare.verdict;
    const color = ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict) ? "var(--amber)" : "var(--muted)";
    meta.push(`<span title="${esc(trServer(t.compare.detail || ""))}" style="color:${color}">${tr("已比对：{verdict}", { verdict: esc(verdict) })}</span>`);
  }
  if (t.instrumental) meta.push(tr("纯音乐"));
  if (t.lyric_review) meta.push(`<span style="color:var(--amber)" title="${esc(trLyricReview(t))}">${tr("待确认")}</span>`);
  if (t.perfect) meta.push(`<span style="color:var(--lime)">${tr("已处理")}</span>`);
  if (t.notbilingual) meta.push(`<span style="color:var(--muted)" title="${tr("人工标记：这首不按双语处理")}">${tr("非双语")}</span>`);
  if (t.verify && ["ok", "warn", "wrong"].includes(t.verify.status)) {
    const vs = t.verify.status === "wrong" ? tr(" 错配") : (t.verify.status === "warn" ? tr(" 疑似") : "");
    meta.push(`<span style="color:${t.verify.status === "ok" ? "var(--lime)" : "var(--amber)"}">${tr("已核对{state} {pct}%", { state: vs, pct: Math.round((t.verify.sim || 0) * 100) })}</span>`);
  }
  const safeIssues = t.issues || [];
  const issues = safeIssues.length ? `<div class="album-issues">${safeIssues.map(i =>
    `<span class="issue ${i.level === "high" ? "bad" : ""}${i.level === "info" ? " info" : ""}" title="${esc(trServer(i.detail))}">${i.level === "info" ? tr("提醒 · ") : ""}${esc(trIssueLabel(i))}<small> · ${esc(trServer(i.detail))}</small></span>`).join("")}</div>`
    : `<div class="sr-sub muted">${tr("无问题")}</div>`;
  const disc = (al.discs || 0) > 1 ? `<small class="muted">${tr("CD{disc} · {track}　", { disc: t.disc || 1, track: esc(t.track_no || "") })}</small>` : "";
  return `<div class="stat-row album-track">
    <div class="sr-check"><input type="checkbox" data-tk="${t.id}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      <div class="sr-name">${disc}${esc(t.name)}</div>
      <div class="sr-sub">${meta.join(" · ")}</div>
      ${issues}
    </div>
    <div class="sr-mid"><span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span></div>
    <div class="sr-tools">${albumTrackToolsHtml(t)}</div>
  </div>`;
}

/* 曲目卡片与单曲动作计划。 */
Object.assign(MLD.detail, {
  trackFixLabel, trackActionPlan, trackActionButtons, albumTrackToolsHtml,
  albumTrackCardHtml,
});
})(window.MLD = window.MLD || {});
