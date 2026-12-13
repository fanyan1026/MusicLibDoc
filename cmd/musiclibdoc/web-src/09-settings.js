(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trAuditAction } = MLD.i18n;
function refreshData() {
  // 并发调用合并成一次；全部拉完再统一重绘，避免扫描完成后统计、专辑、曲目三份数据不同步
  if (MLD.shared.refreshPromise) return MLD.shared.refreshPromise;
  MLD.shared.refreshPromise = Promise.all([MLD.library.loadLibrary(), MLD.library.loadStatus()])
    .then(() => {
      MLD.shared.libStatsSig = JSON.stringify(S.stats || {});
      MLD.main.renderMain();
      if (S.view === "detail") MLD.detail.renderDetail();
      // 顶部「最近入库」的待确认计数要跟着曲库一起更新；但用户正在改路径时
      // 不要整体重绘右侧详情，否则输入框会被重置回原值。
      if (typeof MLD.intake?.loadIntakeQueue === "function" && !MLD.intake.intakeDraftDirty()) MLD.intake.loadIntakeQueue();
    })
    .finally(() => { MLD.shared.refreshPromise = null; });
  return MLD.shared.refreshPromise;
}

// 曲库自动刷新：实时监控与自动刮削是后端自发任务，前端不会跟随它们的进度条，
// 页面开着不动就看不到新入库/补好歌词的歌。定时比对 /api/status 的统计快照，
// 曲目数、缺歌词数等真发生变化时才拉全量曲库重绘，纯查询任务不触发。
async function checkLibraryAutoRefresh() {
  try {
    const d = await api("/api/status");
    const sig = JSON.stringify(d.stats || {});
    if (MLD.shared.libStatsSig === null) { MLD.shared.libStatsSig = sig; return; } // 首次只建基线
    if (sig === MLD.shared.libStatsSig) return;
    // 有写库任务正在跑时跳过：任务结束时 finish() 自己会 refreshData，
    // 避免读到中途态触发多余刷新和误报。自动匹配专辑走 live_items 静默刷新，
    // 也不能在这里弹「曲库已更新」的提示。
    if ((d.running || []).some(j => ["scan", "auto", "watchscan", "resolve"].includes(j.kind))) return;
    // 曲库统计变了，说明后台扫描/自动入库搬过文件：待整理预览可能已经和磁盘
    // 不一致。先标过期，用户下次进入时重算；不要直接覆盖用户正在改的路径。
    MLD.organize.orgMarkPreviewStale();
    await refreshData();
    toast(tr("曲库已更新，列表已自动刷新"), "ok");
  } catch (_) { /* 轮询失败静默，下一轮重试 */ }
}
function startLibraryAutoRefresh() {
  // 30 秒一次；页面不可见时浏览器会节流定时器，回来时靠 visibilitychange 补一次。
  setInterval(() => {
    if (document.visibilityState === "visible") checkLibraryAutoRefresh().catch(() => {});
  }, 30000);
}

/* ---------------- 设置 ---------------- */
function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1024 * 1024 * 1024) return (n / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
  if (n >= 1024) return (n / 1024).toFixed(1) + " KB";
  return n + " B";
}

/* ---------------- 操作记录 ---------------- */

async function openAuditHistory() {
  try {
    const d = await api("/api/audit?limit=200");
    const items = d.items || [];
    const rows = items.map(it => {
      const status = Number(it.status || 0);
      const code = String(it.action_code || "");
      const cls = status >= 400 ? "bad" : ((code === "config_restore" || code === "config_restore_corrupt") ? "warn" : "");
      return `<tr>
        <td>${esc(it.time || "")}</td>
        <td class="${cls}">${esc(trAuditAction(code, it.action || ""))}</td>
        <td>${esc(it.user || "-")}</td>
        <td>${status ? esc(String(status)) : "-"}</td>
        <td>${esc(it.detail || it.target || "")}</td>
      </tr>`;
    }).join("");
    MLD.ui.showModal(tr("操作记录"), tr("最近 200 条写操作与备份回滚"), `
      <div class="hint" style="margin-bottom:12px">${tr("只记录动作、目标、操作者和结果，不保存 Cookie、密码或请求正文。新记录在前。")}</div>
      ${rows ? `<table><thead><tr><th>${tr("时间")}</th><th>${tr("动作")}</th><th>${tr("操作者")}</th><th>${tr("状态")}</th><th>${tr("说明")}</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty">${tr("还没有操作记录。保存设置、扫描、修复、写歌词或还原备份后会出现在这里。")}</div>`}
    `, `<button class="btn small ghost" id="auditModalClose">${tr("关闭")}</button>`);
    const close = $("#auditModalClose");
    if (close) close.addEventListener("click", () => MLD.ui.hideModal());
  } catch (e) {
    toast(tr("读取操作记录失败：{error}", { error: e.message }), "err");
  }
}

function setDrawerTab(name) {
  $$("#drawerTabs .drawer-tab").forEach(b => {
    const on = b.getAttribute("data-dtab") === name;
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", on ? "true" : "false");
  });
  $$("#drawerPanels .drawer-panel").forEach(p => {
    p.classList.toggle("active", p.getAttribute("data-dpanel") === name);
  });
  // 「最近入库」已经移到左侧「待整理」组，不再是设置页，这里不再按需拉账本。
  const panels = $("#drawerPanels");
  if (panels) panels.scrollTop = 0;
  if (name === "library") {
    MLD.settings.loadCacheInfo();
    if (MLD.shared.drawerOpen) MLD.settings.loadDirProbe();
    if (typeof MLD.regions?.loadOrgStyle === "function") MLD.regions.loadOrgStyle();
  } else {
    MLD.settings.stopDirProbeTimer();
    if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  }
  if (name === "cookie") MLD.services.checkCookies();
}

async function openDrawer(tab) {
  // 安装脚本写入的音乐库路径在后端 config.json 里，打开设置时重新拉一次，保证直接带出而不是空框。
  // 拉取失败时绝不能按"空配置"回填：一旦保存就把 music_dirs 等写成空数组，等于清空用户配置。
  S.configLoadFailed = false;
  try { S.config = await api("/api/config"); } catch (e) {
    S.configLoadFailed = true;
    toast(tr("读取设置失败，本次不提供保存：{error}", { error: e.message }), "err");
  }
  const cfgSaveBtn = $("#cfgSave");
  if (cfgSaveBtn) {
    cfgSaveBtn.disabled = !!S.configLoadFailed;
    cfgSaveBtn.title = S.configLoadFailed ? tr("读取设置失败，请关闭后重试") : "";
  }
  const c = S.config;
  $("#cfgDirs").value = (c.music_dirs || []).join("\n");
  $("#cfgScore").value = c.min_match_score != null ? c.min_match_score : 65;
  $("#cfgExisting").value = c.existing_compare || "auto";
  $("#cfgExclude").value = (c.exclude_dirs || []).join(",");
  $("#cfgArtistAliases").value = (c.artist_aliases || []).join("\n");
  $("#cfgArtistSeed").checked = c.artist_alias_seed !== false;
  MLD.tools.fillOrgForm(c);
  // 打开设置时顺手拉一次地区缓存，别让面板一直空着。
  MLD.regions.loadRegions(false);
  const p = c.providers || {};
  $("#cfgLrclib").checked = !!p.lrclib;
  $("#cfgNetease").checked = !!p.netease;
  $("#cfgQq").checked = !!p.qq;
  $("#cfgLrclibContact").value = (c.lrclib || {}).contact || "";
  // Cookie 是只写字段：GET 不回显明文，输入框始终留空；用显眼的标签展示保存状态，
  // 避免用户看到空框误以为「保存了又没了」。
  const cn = $("#cfgCookieNetease"), cq = $("#cfgCookieQq");
  cn.value = ""; cq.value = "";
  MLD.services.renderCookieSaved();
  MLD.services.invalidateCookieState("Netease");
  MLD.services.invalidateCookieState("Qq");
  $("#cfgProxy").value = (c.net || {}).proxy || "";
  $("#cfgIpv4").checked = (c.net || {}).prefer_ipv4 !== false;
  $("#cfgTrustedProxies").value = (c.trusted_proxies || []).join("\n");
  $("#cfgGatewayAdmins").value = (c.gateway_admins || []).join("\n");
  $("#cfgRenameAudio").checked = !!c.rename_audio_with_lrc;
  $("#cfgTagWrite").checked = !!c.tag_write;
  $("#cfgVerifySkipInstr").checked = c.verify_skip_instrumental !== false;
  // 这三项默认是 true，用 !==false 兼容缺少字段的老配置。
  $("#cfgSkipHidden").checked = c.skip_hidden !== false;
  $("#cfgScanWorkers").value = c.scan_workers || 4;
  $("#cfgWriteInstLrc").checked = c.write_instrumental_lrc !== false;
  const a = c.auto_scrape || {};
  $("#cfgAutoEnabled").checked = !!a.enabled;
  $("#cfgAutoBatch").value = a.max_batch || 200;
  const wf = c.watch || {};
  $("#cfgWatchEnabled").checked = wf.enabled !== false;
  $("#cfgWatchDebounce").value = wf.debounce_seconds || 30;
  const n = c.notify || {};
  $("#cfgNotifyEmail").checked = !!n.email_enabled;
  $("#cfgMailHost").value = n.email_host || "";
  $("#cfgMailPort").value = n.email_port || 465;
  $("#cfgMailTls").value = n.email_tls === false ? "0" : "1";
  $("#cfgMailUser").value = n.email_user || "";
  $("#cfgMailPass").value = "";
  $("#cfgMailPass").placeholder = n.email_pass_set ? tr("已保存授权码，留空保持不变") : tr("留空则保持原密码");
  $("#cfgMailFrom").value = n.email_from || "";
  $("#cfgMailTo").value = n.email_to || "";
  $("#cfgNotifyWecom").checked = !!n.wecom_enabled;
  $("#cfgWecomHook").value = "";
  MLD.settings.setWecomHookSaved(!!n.wecom_webhook_set);
  $("#cfgWecomHook").placeholder = n.wecom_webhook_set ? tr("已保存 Webhook，留空保持不变；填新值可覆盖") : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...";
  $("#cfgNotifyDownload").checked = n.on_download !== false;
  $("#cfgNotifyAuto").checked = n.on_auto !== false;
  $("#cfgNotifyError").checked = n.on_error !== false;
  $("#cfgNotifyIngest").checked = !!n.on_ingest;
  $("#cfgUser").value = c.username || "admin";
  $("#cfgPwd").value = "";
  $("#cfgPwdCur").value = "";
  $("#cfgListenPort").value = c.listen_port || 8899;
  setDrawerTab(tab || "library");
  MLD.tools.setDrawerOpen(true);
  MLD.services.loadSourceHealth(false);
  MLD.settings.loadAutoScrapeState();
}

// 自动整理配置回填：设置抽屉与待整理工作台共用同一份表单。
// 库根下第一层文件夹名，给「地区类别表」的文件夹名一列当候选：
// 用户库里可能叫「1」「中文」这种看不出地区的名字，只能由他来指定。
let catDirCandidates = null;

async function loadCatDirCandidates(force) {
  const list = $("#orgCatDirList");
  if (!list) return;
  if (!catDirCandidates || force) {
    try {
      const d = await api("/api/library/top-dirs");
      catDirCandidates = (d && d.names) || [];
    } catch (e) {
      catDirCandidates = [];
      return;
    }
  }
  list.innerHTML = catDirCandidates
    .map(n => `<option value="${MLD.tools.escapeAttr(n)}"></option>`)
    .join("");
}

/* 设置抽屉核心：刷新、操作记录、页签切换、打开抽屉、目录候选。
 * 缓存/通知/体检等面板函数在 09g 中，通过 MLD.settings 运行时调用。
 */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, {
  refreshData, checkLibraryAutoRefresh, startLibraryAutoRefresh, fmtBytes,
  openAuditHistory, setDrawerTab, openDrawer, loadCatDirCandidates,
});
})(window.MLD = window.MLD || {});
