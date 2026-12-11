
/* 当前筛选（含视图内搜索）命中的专辑 —— 「全选」和渲染网格共用同一份口径 */
function viewAlbums() {
  const albums = (S.lib.albums || []).filter(al => {
    if (S.artistFilter && al.artist_id !== S.artistFilter) return false;
    const st = al.stats || {};
    const state = al.state || "";
    if (S.filter === "none") return state === "none";
    if (S.filter === "review") return state === "review";
    if (S.filter === "matched") return !(state === "none" || state === "review");
    if (S.filter === "missing") return (st.missing || 0) > 0;
    if (S.filter === "bad") return (st.bad || 0) > 0;
    if (S.filter === "warn") return (st.warn || 0) + (st.info || 0) > 0;
    if (S.filter === "ok") return (st.ok || 0) > 0;
    return true;
  });
  const kw = (S.search || "").trim().toLowerCase();
  return kw ? albums.filter(al =>
    ((al.name || "") + " " + (al.artist || "") + " " + (al.dir_name || "")).toLowerCase().includes(kw)) : albums;
}

function pageMeta(total, page, size) {
  const pages = Math.max(1, Math.ceil(total / size));
  const cur = Math.min(Math.max(1, Number(page) || 1), pages);
  return { page: cur, pages, start: (cur - 1) * size, end: Math.min(total, cur * size) };
}

function pageNumbers(cur, pages) {
  const out = [];
  const add = n => { if (!out.includes(n)) out.push(n); };
  add(1);
  const from = Math.max(2, cur - 2), to = Math.min(pages - 1, cur + 2);
  if (from > 2) out.push("...");
  for (let n = from; n <= to; n++) add(n);
  if (to < pages - 1) out.push("...");
  add(pages);
  return out;
}

// attr：grid 用 gpage，曲目清单用 spage，避免两套分页按钮互相抢事件
function pagerHtml(page, pages, total, unit, attr) {
  if (!total) return "";
  if (pages <= 1) return `<div class="pager"><span class="pager-info">共 ${total} ${unit}</span></div>`;
  const nums = pageNumbers(page, pages).map(n => n === "..."
    ? '<span class="pager-gap">…</span>'
    : `<button class="mini page-btn ${n === page ? "active" : ""}" data-${attr}="${n}"${n === page ? ' aria-current="page"' : ""}>${n}</button>`).join("");
  return `<div class="pager">
    <button class="mini page-btn" data-${attr}="${page - 1}"${page <= 1 ? " disabled" : ""}>上一页</button>
    ${nums}
    <button class="mini page-btn" data-${attr}="${page + 1}"${page >= pages ? " disabled" : ""}>下一页</button>
    <span class="pager-info">第 ${page}/${pages} 页 · 共 ${total} ${unit}</span>
  </div>`;
}

function setPager(html) {
  const el = $("#pageFoot");
  if (!el) return;
  el.innerHTML = html || "";
  el.classList.toggle("hidden", !html);
  if (!el.dataset.bound) {
    el.dataset.bound = "1";
    el.addEventListener("click", e => {
      const btn = e.target.closest("[data-gpage],[data-spage]");
      if (!btn || btn.disabled) return;
      const p = Number(btn.getAttribute("data-gpage") || btn.getAttribute("data-spage"));
      if (!Number.isFinite(p)) return;
      if (btn.hasAttribute("data-gpage")) {
        S.gridPage = p;
        renderGrid();
      } else {
        S.statPage = p;
        // 目录模式下分页必须重绘目录曲目列表；之前固定调 renderTrackResults()
        // 会在 statKind 为空时回退成「全库警告列表」，把主视图换掉。
        if (S.sideTab === "dir") renderDirTracks();
        else renderTrackResults();
      }
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  }
}

function renderGrid() {
  const matched = viewAlbums();
  const kw = (S.search || "").trim();
  const artist = S.artistFilter ? (S.lib.artists || []).find(a => a.id === S.artistFilter) : null;
  if (!matched.length) {
    $("#mainView").innerHTML = `<div class="empty">${kw ? "没有匹配的专辑" : (artist ? "该艺术家没有符合条件的专辑" : "没有符合条件的专辑，先扫描或换个筛选")}</div>`;
    setPager("");
    return;
  }
  // 分页渲染：一页固定 24 张，几千张专辑也不会一次塞满 DOM
  const pg = pageMeta(matched.length, S.gridPage, GRID_PAGE_SIZE);
  S.gridPage = pg.page;
  const shown = matched.slice(pg.start, pg.end);
  $("#mainView").innerHTML = `
    <div class="grid">${shown.map(al => `
      <div class="card" data-album="${al.id}">
        <div class="cover">
          ${al.cover ? `<img src="${esc(mediaUrl(al.cover))}" loading="lazy" decoding="async" onerror="this.replaceWith('♪')">` : "♪"}
          <label class="sel"><input type="checkbox" class="card-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}></label>
        </div>
        <div class="card-body">
          <h3 title="${esc(al.name)}">${esc(al.name)} ${albumStateTags(al)}</h3>
          ${albumNameLine(al)}
          <p>${esc(al.artist)} · ${(al.stats || {}).tracks || 0} 首${(al.discs || 0) > 1 ? ` · ${al.discs} 碟` : ""}</p>
          <div class="tags">${albumIssueTags(al)}</div>
          <div class="card-actions">
            ${albumCardActions(al)}
          </div>
        </div>
      </div>`).join("")}</div>`;
  setPager(pagerHtml(pg.page, pg.pages, matched.length, "张", "gpage"));
  $$("#mainView .card-check").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-album");
    if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
    renderTree(); updateSelInfo(); renderToolActions();
  }));
  $$("#mainView [data-act]").forEach(btn => btn.addEventListener("click", async () => {
    const act = btn.getAttribute("data-act");
    const id = btn.getAttribute("data-album");
    if (act === "clearArtist") {
      S.artistFilter = "";
      S.gridPage = 1;
      S.selAlbums.clear();
      renderMenu();
      renderMain();
      renderTree();
      return;
    }
    if (act === "view") return openAlbum(id);
    if (act === "match") return autoMatchAlbum(albumById(id));
    if (act === "confirmalbum") return confirmAlbumSuggestion(albumById(id));
    if (act === "verify") return verifyContent([id]);
    if (act === "dl") return openAlbumPlan([id], false, "download");
    if (act === "tag") return scrapeAlbumTags([id]);
  }));
}

function bindGridSearch() {
  const input = $("#gridSearch");
  if (!input) return;
  let timer = null;
  input.addEventListener("input", e => {
    // 目录模式：搜词存 S.dirSearch，刷新右侧曲目列表；专辑模式照旧存 S.search。
    // 回调触发时要核对模式仍是输入时的模式：180ms 内切了专辑/目录，旧模式
    // 的回调会把刚画好的新视图盖掉。
    const dirMode = S.sideTab === "dir";
    clearTimeout(timer);
    if (dirMode) {
      S.dirSearch = e.target.value;
      S.statPage = 1;
      timer = setTimeout(() => {
        if (S.sideTab !== "dir") return;
        renderDirTracks();
        refocusSearch(input);
      }, 180);
      return;
    }
    S.search = e.target.value;
    S.gridPage = 1;
    timer = setTimeout(() => {
      if (S.sideTab === "dir") return;
      renderGrid();
      refocusSearch(input);
    }, 180);
  });
}

// 搜索输入后重新聚焦并把光标放到末尾（渲染会重建 DOM，输入框本身不变但焦点可能丢）。
function refocusSearch(input) {
  const again = input || $("#gridSearch");
  if (!again) return;
  again.focus();
  const v = again.value;
  again.setSelectionRange(v.length, v.length);
}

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
  if (b) b.textContent = open ? "收起设置" : "更多设置";
}

async function openAlbum(id) {
  S.currentAlbum = id;
  S.view = "detail";
  S.filter = "all";
  S.statKind = null;
  if (isNarrow()) setSidebar(false);
  renderMenu();
  // 曲目明细不在首屏下发：先画专辑头，补拉曲目后再画曲目列表。
  S.detailLoading = true;
  renderDetail();
  await ensureAlbumTracks(id);
  // 补拉期间用户可能已切回网格或打开了另一张专辑：此时不能再画这张旧视图，
  // 也不能把新专辑的 detailLoading 提前清掉。
  if (S.view !== "detail" || S.currentAlbum !== id) return;
  S.detailLoading = false;
  renderDetail();
}


function trackFixLabel(t) {
  const issue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || {};
  const byAction = {
    rename_lrc: "重命名歌词",
    adopt_named_lrc: "改用同名歌词",
    rename_audio: "重命名音频",
    fix_lrc_meta: "补齐抬头",
    fix_tags: "修复标签",
    merge_bilingual: "整理双语",
    convert_encoding: "修复编码",
    repair_timeline: "修复时间轴",
    adopt_lrc: "配对歌词",
    to_simplified: "转简体",
    to_traditional: "转繁体",
  };
  const byCode = {
    tag_mismatch: "修复标签",
    lrc_no_title: "补齐抬头",
    bilingual_unmerged: "整理双语",
    lyric_duplicated: "整理重复行",
    encoding_bad: "修复编码",
    timeline_invalid: "修复时间轴",
    filename_mismatch: "重命名歌词",
    lrc_orphan: "配对歌词",
    traditional_text: "转简体",
  };
  return byAction[issue.fix] || byCode[issue.code] || "修复此问题";
}

function trackActionPlan(t, opts) {
  const q = opts || {};
  const inst = !!(t.manual && t.manual.instrumental);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const hasInline = !!(t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch" || i.code === "inline_only"));
  const fixable = hasFixable(t);
  const fixIssue = (t.issues || []).find(i => i.fix && !i.manual && i.fix !== "download_lyric" && i.fix !== "replace_lyric") || null;
  const fixCode = fixIssue ? fixIssue.code : "";
  const needsReplace = (t.issues || []).some(i => i.code === "lrc_wrong" || i.fix === "replace_lyric");
  const compareBad = !!(t.compare && ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict));
  let primary;
  if (!hasLrc && !inst) primary = { act: "cand", label: "智能匹配", title: "这首歌没有歌词，先检索候选" };
  else if (needsReplace) primary = { act: "cand", label: "智能匹配", title: "当前歌词疑似错配，重新检索候选" };
  else if (fixable) primary = { act: "fix", label: trackFixLabel(t), title: "只按这首歌当前的问题做本地修复", code: fixCode };
  else if (compareBad) primary = { act: "preview", label: "预览对比", title: "查看本地歌词与平台差异" };
  else primary = { act: "play", label: "试听核对", title: "边听边核对歌词时间轴" };
  let secondary = null;
  if (hasLrc) {
    if (primary.act === "play") secondary = { act: "preview", label: "预览", title: "查看当前 .lrc 内容" };
    else secondary = { act: "play", label: "试听核对", title: "边听边核对歌词时间轴" };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled, code) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled, code: code || "" });
  };
  add("cand", "智能匹配", "多源检索并评估歌词");
  if (fixable) add("fix", "修复", "按当前问题做本地修复", false, fixCode);
  if (hasLrc) add("inwrite", "写入内嵌", "把同名 .lrc 写入音频内嵌歌词，会先备份并确认");
  if (hasInline) add("inexport", "导出 lrc", "把音频内嵌歌词导出成同名 .lrc");
  add("preview", "预览", "查看当前 .lrc 内容");
  add("edit", "编辑", "编辑当前 .lrc 并保存");
  add("play", "试听核对", "边听边核对歌词时间轴");
  add("inst", inst ? "取消纯音乐" : "标纯音乐", inst ? "取消纯音乐标记" : "纯音乐：写占位歌词；若已有错配歌词会先备份再替换为占位，不再按缺歌词处理");
  add("perf", t.perfect ? "取消已处理" : "标已处理", "歌词文件不变就不再处理这首歌");
  if (t.notbilingual || (t.issues || []).some(i => i.code === "bilingual_unmerged")) {
    add(t.notbilingual ? "unnb" : "nb", t.notbilingual ? "取消非双语" : "不是双语", "这首的中英同行不是译文，标记后不再报双语未整理");
  }
  if (q.showAlbum && t.album_id) add("album", "查看专辑", "打开这首歌所属的专辑");
  if (S.config.rename_audio_with_lrc && t.tag_title) add("renaudio", "重命名音频", "按音频元数据的「音轨号 - 歌名 - 歌手」重命名；文件名已一致时跳过");
  add("meta", "编辑标签", "只改这一首的标题/演唱者/专辑/专辑艺人/轨号；写入前备份，不动其他曲目");
  add("tag", "刮削标签", "用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词");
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
  const st = ({ bad: "严重", warn: "警告", ok: "正常" })[t.status] || esc(t.status || "");
  const meta = [];
  if (t.duration) meta.push(Number(t.duration).toFixed(0) + "s");
  if (t.title) meta.push(esc(t.title));
  if (t.artist_raw && t.artist_raw !== al.artist) meta.push("艺人 " + esc(t.artist_raw));
  if (t.compare && t.compare.verdict) {
    const verdict = {
      same: "与平台一致", local_better: "本地更优", remote_better: "平台更优",
      text_wrong: "正文不符", doubt: "存疑", axis_ok: "时间轴达标", axis_short: "时间轴偏短"
    }[t.compare.verdict] || t.compare.verdict;
    const color = ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict) ? "var(--amber)" : "var(--muted)";
    meta.push(`<span title="${esc(t.compare.detail || "")}" style="color:${color}">已比对：${esc(verdict)}</span>`);
  }
  if (t.instrumental) meta.push("纯音乐");
  if (t.lyric_review) meta.push(`<span style="color:var(--amber)" title="${esc(t.lyric_review)}">待确认</span>`);
  if (t.perfect) meta.push('<span style="color:var(--lime)">已处理</span>');
  if (t.notbilingual) meta.push('<span style="color:var(--muted)" title="人工标记：这首不按双语处理">非双语</span>');
  if (t.verify && ["ok", "warn", "wrong"].includes(t.verify.status)) {
    const vs = t.verify.status === "wrong" ? " 错配" : (t.verify.status === "warn" ? " 疑似" : "");
    meta.push(`<span style="color:${t.verify.status === "ok" ? "var(--lime)" : "var(--amber)"}">已核对${vs} ${Math.round((t.verify.sim || 0) * 100)}%</span>`);
  }
  const safeIssues = t.issues || [];
  const issues = safeIssues.length ? `<div class="album-issues">${safeIssues.map(i =>
    `<span class="issue ${i.level === "high" ? "bad" : ""}${i.level === "info" ? " info" : ""}" title="${esc(i.detail)}">${i.level === "info" ? "提醒 · " : ""}${esc(i.label || i.code)}<small> · ${esc(i.detail)}</small></span>`).join("")}</div>`
    : '<div class="sr-sub muted">无问题</div>';
  const disc = (al.discs || 0) > 1 ? `<small class="muted">CD${t.disc || 1} · ${esc(t.track_no || "")}　</small>` : "";
  return `<div class="stat-row album-track">
    <div class="sr-check"><input type="checkbox" data-tk="${t.id}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="选择 ${esc(t.name)}"></div>
    <div class="sr-main">
      <div class="sr-name">${disc}${esc(t.name)}</div>
      <div class="sr-sub">${meta.join(" · ")}</div>
      ${issues}
    </div>
    <div class="sr-mid"><span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span></div>
    <div class="sr-tools">${albumTrackToolsHtml(t)}</div>
  </div>`;
}

function albumDetailPlan(al) {
  const ui = albumUiState(al);
  let primary, secondary = null;
  if (!ui.matched) {
    primary = { act: "autoresolve", label: "匹配专辑", title: "只建立平台专辑映射，不下载歌词" };
    // 未匹配也保留下载入口：先选平台专辑（元数据），再进入歌词预览。
    secondary = { act: "dlalbum", label: "下载歌词", title: "先选平台专辑（元数据），再进入歌词预览；确认后才写盘" };
  } else {
    primary = {
      act: "dlalbum",
      label: ui.missing ? `下载歌词（补缺 ${ui.missing} 首）` : "下载歌词",
      title: "按整张专辑生成补缺与差异预览；已有且差异不大的歌词默认保留，确认后才写盘",
    };
    secondary = { act: "verifyalbum", label: "核对歌词", title: "只读核对，不改文件" };
  }
  const more = [];
  const seen = new Set([primary.act, secondary && secondary.act].filter(Boolean));
  const add = (act, label, title, disabled) => {
    if (seen.has(act)) return;
    seen.add(act);
    more.push({ act, label, title, disabled: !!disabled });
  };
  add("versions", "手动选版本", "从平台候选挑一个版本，只建立映射；要下载再点「下载歌词」");
  add("tagalbum", "刮削标签与封面", "先读取平台结果，逐首确认/修改后再写入；不改歌词");
  add("editalbumtags", "整张改标签", "把这张专辑的所有曲目一起改专辑名、专辑艺人、演唱者与封面；标题和轨号不动");
  if (ui.fixable) add("fixalbum", `修复本专辑（${ui.fixable} 首）`, "只做本地确定性修复");
  add("verifyalbum", "核对歌词", "只读核对，不改文件");
  if (ui.matched) add("redownloadalbum", "强制重新下载", "覆盖整张专辑的非锁定歌词；先在预览里确认", false);
  if (ui.matched) add("unmatchalbum", "取消匹配", "清除平台匹配，恢复为未匹配；不动音频标签和歌词");
  return { primary, secondary, more };
}

function renderDetail() {
  setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return renderGrid(); }
  $("#mainView").innerHTML = `
    <div class="detail-head">
      ${al.cover ? `<img src="${mediaUrl(al.cover)}" onerror="this.style.display='none'">` : ""}
      <div>
        <h2>${esc(al.name)} ${albumStateTags(al)}</h2>
        <p>${esc(al.artist)} · ${al.stats.tracks} 首${(al.discs || 0) > 1 ? ` · ${al.discs} 碟（已合并不拆分）` : ""} · ${al.stats.missing} 首缺歌词 · ${al.stats.issues} 处问题</p>
        ${(al.songs_total || 0) > 0 && al.stats.tracks > al.songs_total ? `<p style="font-size:12px;color:var(--amber);margin:2px 0 0">提醒：本地 ${al.stats.tracks} 首，平台专辑 ${al.songs_total} 首；多出的 ${al.stats.tracks - al.songs_total} 首没有平台槽位，不会按歌名换源。</p>` : ""}
        ${al.name_source ? `<p class="muted" style="font-size:12px">专辑名来源：${esc(al.name_source)}${al.platform_id ? " · id " + esc(al.platform_id) : ""}${al.year ? " · " + al.year : ""}${al.dir_name && al.dir_name !== al.name ? `｜文件夹名：${esc(al.dir_name)}` : ""}</p>` : ""}
        <p class="muted" style="font-size:12px">${esc(al.dir || al.path || "")}</p>
      </div>
      <div class="spacer"></div>
      <div class="detail-actions-wrap">
        <button class="btn small ghost" data-act="back">← 返回专辑</button>
        ${(() => {
          const plan = albumDetailPlan(al);
          const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
          return `<div class="row-actions">${all.map((x, i) =>
            `<button class="btn small ${i === 0 ? "primary" : "ghost"}" data-act="${x.act}"${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`).join("")}</div>`;
        })()}
      </div>
    </div>
    <div class="stat-list album-track-list">
      ${S.detailLoading ? '<div class="empty">正在读取曲目…</div>' : (al.tracks || []).map(t => albumTrackCardHtml(t, al)).join("")}
    </div>`;
  $$("#mainView [data-act]").forEach(b => b.addEventListener("click", () => {
    const act = b.getAttribute("data-act");
    if (act === "back") { S.view = "albums"; S.currentAlbum = null; S.selTracks.clear(); S.filter = "all"; S.statKind = null; renderMain(); }
    else if (act === "dlalbum") openAlbumPlan([al.id], false, "download");
    else if (act === "redownloadalbum") downloadAlbumFlow(al.id, { forceAll: true });
    else if (act === "autoresolve") autoMatchAlbum(al);
    else if (act === "confirmalbum") confirmAlbumSuggestion(al);
    else if (act === "versions") openVersions(al.id, { matchOnly: true });
    else if (act === "unmatchalbum") unmatchAlbum(al);
    else if (act === "fixalbum") fixAlbum(al);
    else if (act === "tagalbum") scrapeAlbumTags([al.id]);
    else if (act === "editalbumtags") {
      // 整张改标签 = 先勾上这张专辑的全部曲目，再走已有的「快速修改标签」，
      // 只写专辑名/专辑艺人/演唱者/封面，标题与轨号不动。
      S.selTracks.clear();
      (al.tracks || []).forEach(t => S.selTracks.add(t.id));
      if (typeof updateSelInfo === "function") updateSelInfo();
      const dir = al.dir || al.path || "";
      if (!dir) toast("这张专辑没有目录路径，无法整张改标签", "err");
      else openDirTagsEditor(dir);
    }
    else if (act === "verifyalbum") verifyContent([al.id]);
    else if (act === "cand") openCandidates(b.getAttribute("data-track"));
    else if (act === "preview") previewTrack(b.getAttribute("data-track"));
    else if (act === "edit") openEditor(b.getAttribute("data-track"));
    else if (act === "play") playTrack(b.getAttribute("data-track"));
    else if (act === "fix") fixTrackCode(b.getAttribute("data-track"), b.getAttribute("data-code"));
    else if (act === "inwrite") inlineWrite(b.getAttribute("data-track"));
    else if (act === "inexport") inlineExport(b.getAttribute("data-track"));
    else if (act === "inst" || act === "uninst") {
      const id = b.getAttribute("data-track"), current = trackById(id);
      flagTrack(id, "instrumental", act === "uninst" ? false : !(current && current.manual && current.manual.instrumental));
    } else if (act === "perf" || act === "unperf") {
      const id = b.getAttribute("data-track"), current = trackById(id);
      flagTrack(id, "perfect", act === "unperf" ? false : !(current && current.perfect));
    }
    else if (act === "nb") flagTrack(b.getAttribute("data-track"), "notbilingual", true);
    else if (act === "unnb") flagTrack(b.getAttribute("data-track"), "notbilingual", false);
    else if (act === "tag") scrapeTrackTags(b.getAttribute("data-track"));
    else if (act === "renaudio") renameAudioTrack(b.getAttribute("data-track"));
    else if (act === "meta") openTrackMetaEditor(trackById(b.getAttribute("data-track")), null);
  }));
  $$("#mainView [data-tk]").forEach(box => box.addEventListener("change", () => {
    const tid = box.getAttribute("data-tk");
    if (box.checked) S.selTracks.add(tid); else S.selTracks.delete(tid);
    updateSelInfo();
  }));
}

/* ---------------- 动作 ---------------- */
function confirmDo(title, bodyHtml, okText, onOk) {
  // 统一确认框：只能点「关闭」或点确认按钮关掉（1.8.31 起遮罩点击一律不关）
  showModal(title, "", `
    <div class="hint" style="font-size:14px;line-height:1.8">${bodyHtml}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-cfm="no">取消</button>
      <button class="btn small primary" data-cfm="yes">${esc(okText || "确定")}</button>
    </div>`);
  $$("#modalBody [data-cfm]").forEach(b => b.addEventListener("click", () => {
    const yes = b.getAttribute("data-cfm") === "yes";
    hideModal();
    if (yes) onOk();
  }));
}
