(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, mediaUrl, GRID_PAGE_SIZE, toast } = MLD.core;
const { tr, trServer, trIssueLabel, trLyricReview } = MLD.i18n;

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
  if (pages <= 1) return `<div class="pager"><span class="pager-info">${tr("共 {total} {unit}", { total, unit })}</span></div>`;
  const nums = pageNumbers(page, pages).map(n => n === "..."
    ? '<span class="pager-gap">…</span>'
    : `<button class="mini page-btn ${n === page ? "active" : ""}" data-${attr}="${n}"${n === page ? ' aria-current="page"' : ""}>${n}</button>`).join("");
  return `<div class="pager">
    <button class="mini page-btn" data-${attr}="${page - 1}"${page <= 1 ? " disabled" : ""}>${tr("上一页")}</button>
    ${nums}
    <button class="mini page-btn" data-${attr}="${page + 1}"${page >= pages ? " disabled" : ""}>${tr("下一页")}</button>
    <span class="pager-info">${tr("第 {page}/{pages} 页 · 共 {total} {unit}", { page, pages, total, unit })}</span>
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
        // 目录模式下分页必须重绘目录曲目列表；之前固定调 MLD.library.renderTrackResults()
        // 会在 statKind 为空时回退成「全库警告列表」，把主视图换掉。
        if (S.sideTab === "dir") MLD.library.renderDirTracks();
        else MLD.library.renderTrackResults();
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
    $("#mainView").innerHTML = `<div class="empty">${kw ? tr("没有匹配的专辑") : (artist ? tr("该艺术家没有符合条件的专辑") : tr("没有符合条件的专辑，先扫描或换个筛选"))}</div>`;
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
          <h3 title="${esc(al.name)}">${esc(al.name)} ${MLD.main.albumStateTags(al)}</h3>
          ${MLD.main.albumNameLine(al)}
          <p>${esc(al.artist)} · ${tr("{n} 首", { n: (al.stats || {}).tracks || 0 })}${(al.discs || 0) > 1 ? tr(" · {n} 碟", { n: al.discs }) : ""}</p>
          <div class="tags">${MLD.main.albumIssueTags(al)}</div>
          <div class="card-actions">
            ${MLD.main.albumCardActions(al)}
          </div>
        </div>
      </div>`).join("")}</div>`;
  setPager(pagerHtml(pg.page, pg.pages, matched.length, tr("张"), "gpage"));
  $$("#mainView .card-check").forEach(cb => cb.addEventListener("change", () => {
    const id = cb.getAttribute("data-album");
    if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
    MLD.tree.renderTree(); MLD.main.updateSelInfo(); MLD.main.renderToolActions();
  }));
  $$("#mainView [data-act]").forEach(btn => btn.addEventListener("click", async () => {
    const act = btn.getAttribute("data-act");
    const id = btn.getAttribute("data-album");
    if (act === "clearArtist") {
      S.artistFilter = "";
      S.gridPage = 1;
      S.selAlbums.clear();
      MLD.main.renderMenu();
      MLD.main.renderMain();
      MLD.tree.renderTree();
      return;
    }
    if (act === "view") return openAlbum(id);
    if (act === "match") return MLD.actions.autoMatchAlbum(MLD.actions.albumById(id));
    if (act === "confirmalbum") return MLD.actions.confirmAlbumSuggestion(MLD.actions.albumById(id));
    if (act === "verify") return MLD.actions.verifyContent([id]);
    if (act === "dl") return MLD.main.openAlbumPlan([id], false, "download");
    if (act === "tag") return MLD.actions.scrapeAlbumTags([id]);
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
        MLD.library.renderDirTracks();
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
  setPager("");
  const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
  if (!al) { S.view = "albums"; return renderGrid(); }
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
      ${S.detailLoading ? `<div class="empty">${tr("正在读取曲目…")}</div>` : (al.tracks || []).map(t => albumTrackCardHtml(t, al)).join("")}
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

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.detail / MLD.ui。 */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, {
  viewAlbums, pageMeta, pageNumbers, pagerHtml, setPager, renderGrid, bindGridSearch,
  refocusSearch, isNarrow, setSidebar, setMoreTools, openAlbum, trackFixLabel,
  trackActionPlan, trackActionButtons, albumTrackToolsHtml, albumTrackCardHtml,
  albumDetailPlan, renderDetail,
});
MLD.ui = MLD.ui || {};
MLD.ui.confirmDo = confirmDo;
})(window.MLD = window.MLD || {});
