(function (MLD) {
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trApiItem, trServer } = MLD.i18n;
// fmtBytes 由 09h 定义、加载晚于本段：运行时取。
const fmtBytes = (n) => MLD.settings.fmtBytes(n);

// 抽屉是否真的打开：cacheSectionVisible 只看 panel 是否 active，
// 请求在关闭抽屉之后才返回时仍会判定「可见」，必须再看这个状态。
function cacheSectionVisible() {
  // 注意：openDrawer 里是先 setDrawerTab（触发本函数）再 setDrawerOpen(true)，
  // 所以这里不能判断 #drawer 是否 hidden，否则首次打开永远判定为不可见。
  // 抽屉关闭时由 setDrawerOpen(false) 主动清掉定时器。
  const panel = document.querySelector('#drawerPanels .drawer-panel[data-dpanel="library"]');
  return !panel || panel.classList.contains("active");
}

// 任务占用时按钮会被禁用；停在这里时每 5 秒重查一次，任务结束后自动恢复，
// 不需要用户反复重开设置页。
async function loadCacheInfo() {
  const box = $("#cacheInfo");
  const btn = $("#btnCacheClear");
  const cbtn = $("#btnCoverGc");
  if (!box) return;
  if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
  try {
    const d = await api("/api/cache");
    const files = Number(d.files) || 0;
    const cfiles = Number(d.cover_files) || 0;
    const lfiles = Number(d.cover_legacy_files) || 0;
    const limit = Number(d.cover_limit_bytes) || 0;
    const isSoft = !!d.cover_limit_is_soft;
    const fileErrs = Number(d.cover_file_errors) || 0;
    // 目录不可读，或只是个别缓存文件读失败，都要提示（后端已区分文案）。
    const statsErr = (d.cover_readable === false || fileErrs > 0) ? String(d.cover_stats_error || tr("缓存统计异常")) : "";
    let legacy = "";
    if (lfiles > 0) {
      legacy = `<br><span class="muted">${tr("旧版封面 / 专辑缩略图缓存：{files} 个，共 {size}（<code>data/covers/*.jpg</code>，含当前专辑目录封面的派生缩略图，删除后按需重建）", { files: lfiles, size: fmtBytes(d.cover_legacy_bytes) })}</span>`;
    }
    box.innerHTML = tr("试听缓存：<b>{files}</b> 个文件，共 <b>{size}</b>（<code>data/playcache</code>）<br>", { files, size: fmtBytes(d.bytes) })
      + tr("封面缓存（新）：<b>{files}</b> 个文件（含缩略图），共 <b>{size}</b>", { files: cfiles, size: fmtBytes(d.cover_bytes) })
      + (limit > 0 ? tr("（{kind} {limit}，仅回收无引用旧图）", { kind: isSoft ? tr("软上限") : tr("上限"), limit: fmtBytes(limit) }) : "")
      + legacy
      + (statsErr ? `<br><span class="bad">${tr("封面缓存统计失败：{error}（计数可能为 0，可点「清理封面缓存」查看具体错误）", { error: esc(statsErr) })}</span>` : "");
    if (btn) btn.disabled = files === 0;
    if (cbtn) {
      // 目录读不了时计数为 0 不代表空缓存：保留按钮，让用户能触发并看到失败提示。
      const empty = !statsErr && cfiles === 0 && lfiles === 0;
      // job_busy 与后端 /api/cover/gc 的 ScanJobBusy 是同一个标志，
      // 任务类型增减时前端不需要跟着改。
      const busy = !!d.job_busy;
      cbtn.disabled = empty || busy;
      cbtn.textContent = busy ? tr("任务进行中，结束后可清理") : tr("清理封面缓存");
      cbtn.title = busy ? tr("扫描/修复/整理等任务正在写盘，此时清理可能误删尚未写入曲库的新封面") : (statsErr ? tr("统计失败，仍可尝试清理；目录不可写时会提示删除失败数") : "");
      // 只在设置页当前可见时轮询，关闭抽屉/切走标签后自然停止。
      if (busy && MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    }
  } catch (e) {
    box.innerHTML = `<span class="bad">${tr("读取失败：{error}", { error: esc(e.message) })}</span>`;
    if (btn) btn.disabled = true;
    if (cbtn) cbtn.disabled = true;
  }
}

// 长轮询：只问互斥状态，不重新统计封面目录。任务一结束接口立即返回，
// 再刷新一次缓存信息恢复按钮（恢复延迟 ≈ 200ms，而不是固定 5 秒）。
async function pollCoverBusy() {
  MLD.shared.cacheBusyTimer = null;
  let st;
  try { st = await api("/api/cover/gc/status?wait=1"); }
  catch (e) {
    // 单次请求失败不能让按钮永远卡在「任务进行中」：保留错误提示，稍后重试。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 5000);
    return;
  }
  if (!st || !st.job_busy) { await loadCacheInfo(); return; }
  if (MLD.shared.drawerOpen && cacheSectionVisible()) MLD.shared.cacheBusyTimer = setTimeout(pollCoverBusy, 500);
}

function clearCoverCache() {
  MLD.ui.confirmDo(tr("清理封面缓存"),
    tr("清理 <code>data/covers</code> 下所有「曲库无引用」的封面：包括内容寻址缓存（<code>obj/</code>）、旧版 <code>embedded-*.jpg</code> 和专辑目录缩略图（32/64 位十六进制命名，删除后按需重建）。<br>刚写入 2 分钟内的文件会保留（防止误删正在落盘的新封面），正在扫描时会被拒绝；专辑目录里的 <code>cover.jpg</code> 和音乐文件不会被删除。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCoverGc");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cover/gc", { method: "POST" });
        // 删除失败或文件无法检查（权限/IO）时都用警告色，别让用户以为全部成功。
        const trouble = Number(d.failed || 0) + Number(d.stat_failed || 0);
        const msg = d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("封面缓存已清理"));
        toast(msg, trouble > 0 ? "warn" : "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理封面缓存");
        await loadCacheInfo();
      }
    });
}

function clearPlayCache() {
  MLD.ui.confirmDo(tr("清理试听缓存"),
    tr("只会删除 <code>data/playcache</code> 里的试听副本，不会碰音乐库和歌词。<br>删除后下次试听会按需重新生成。"),
    tr("确认清理"), async () => {
      const btn = $("#btnCacheClear");
      if (btn) { btn.disabled = true; btn.textContent = tr("清理中…"); }
      try {
        const d = await api("/api/cache/clear", { method: "POST" });
        toast(d.message_code
          ? trApiItem({ error_code: d.message_code, error_params: d.message_params, error: d.message })
          : (trServer(d.message) || tr("试听缓存已清理")), "ok");
      } catch (e) {
        toast(tr("清理失败：{error}", { error: e.message }), "err");
      } finally {
        if (btn) btn.textContent = tr("清理试听缓存");
        await loadCacheInfo();
      }
    });
}

/* 缓存面板：试听/封面统计、任务占用轮询、清理入口。 */
Object.assign(MLD.settings, {
  cacheSectionVisible, loadCacheInfo, pollCoverBusy, clearCoverCache, clearPlayCache,
});
})(window.MLD = window.MLD || {});
