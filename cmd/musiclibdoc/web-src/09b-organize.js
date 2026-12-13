(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;

/* ---------------- 自动整理：只读预览 ----------------
 * 这一步只把「待整理」目录里的文件算成目标路径，不落任何改动。
 * 结果直接铺在设置抽屉里，不弹窗——需要逐行核对规则时，表格比弹窗好用。
 */
/* 整理表单快照：预览、执行、保存共用同一份取值。
   以前预览/执行都只读已保存配置，用户改完目录/模板没点保存就直接预览，看到的是旧配置算的路径，
   只有「删除源文件」来自当前表单，很容易按旧目录搬文件。 */
function orgFormSnapshot() {
  const v = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const c = (id, def) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const cat = MLD.tools.orgCategoryTablePayload();
  return {
    inbox: v("cfgOrgInbox").trim(),
    root: v("cfgOrgRoot").trim(),
    template: v("cfgOrgTemplate").trim(),
    overwrite: v("cfgOrgOverwrite", "quality") || "quality",
    delete_source: c("cfgOrgDeleteSource", true),
    reuse_album_dir: c("cfgOrgReuseAlbum", true),
    auto_ingest: c("cfgOrgAutoIngest", false),
    auto_ingest_delay: Math.min(3600, Math.max(30, Number(v("cfgOrgAutoDelay", "120")) || 120)),
    verify_integrity: c("cfgOrgVerifyIntegrity", true),
    ffmpeg_path: v("cfgOrgFfmpegPath").trim(),
    categories: cat.categories,
    // 与保存时同一套取值：预览/执行看到的就是表格当前的样子。
    regions: MLD.tools.orgRegionsPayload(),
  };
}

/* 任务失败/取消时的统一文案：别把失败收尾成「结束了，去下一步」。 */
function jobFailText(j, what) {
  const st = (j && j.status) || "error";
  if (st === "cancelled") return tr("{what}已取消，未完成的文件保持原样", { what });
  const err = ((j && j.logs) || []).filter(l => (l.level || l.l) === "error").pop();
  const detail = err ? (err.m || err.message || err.msg || "") : "";
  const base = tr("{what}失败", { what });
  return base + (detail ? tr("：{detail}", { detail }) : tr("（详见任务日志）"));
}

// 预览过期只提示，不立刻重算：用户可能正在改路径/标签，直接重绘会吞掉输入。
let orgPreviewSeq = 0;      // 只让最后一次预览请求生效
let orgStaleMarkSeq = 0;    // 预览在途时被标过期的次数
function orgMarkPreviewStale() {
  // 即使当前还没有预览结果，也要记一次：预览请求可能正好在途，
  // 返回后要靠这个序号判断“计算期间目录变过”，不能再把结果当最新。
  orgStaleMarkSeq++;
  if (!S.orgPreviewData) return;
  S.orgPreviewStale = true;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.remove("hidden");
}
function orgClearPreviewStale() {
  S.orgPreviewStale = false;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.add("hidden");
}

async function previewOrganize() {
  const body = $("#orgPreviewBody");
  const btn = $("#btnOrgPreview");
  const seq = ++orgPreviewSeq;
  const staleSeq = orgStaleMarkSeq;
  orgClearPreviewStale();
  if (body) body.innerHTML = `<div class="hint">${tr("正在计算目标路径…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("计算中…"); }
  try {
    const d = await api("/api/organize/preview", {
      method: "POST",
      body: JSON.stringify({ organize: orgFormSnapshot() }),
    });
    // 用户连点两次或切换参数时，旧请求回来不要覆盖新结果。
    if (seq !== orgPreviewSeq) return;
    S.orgPreviewData = d;
    // 计算期间自动入库可能已经搬走文件；那时不能把“过期”横幅关掉，
    // 否则这份刚算出来的列表会被当成最新结果。
    if (staleSeq === orgStaleMarkSeq) orgClearPreviewStale();
    else orgMarkPreviewStale();
    MLD.tools.renderToolFolders();
    MLD.organize.renderOrganizePreview(d);
  } catch (e) {
    if (seq !== orgPreviewSeq) return;
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("预览失败"))}</div>`;
    S.orgPreviewData = { items: [], failed: true };
    MLD.tools.renderToolFolders();
  } finally {
    if (seq === orgPreviewSeq && btn) { btn.disabled = false; btn.textContent = tr("预览整理"); }
  }
}

function orgBadge(it) {
  // 缺标签的路径会落到「未知艺人 / 未知专辑」目录，先于冲突判定：
  // 否则「同名已存在」会盖掉真正的原因，看起来像只是撞了重名文件。
  if (it.blocked) {
    return `<span class="org-badge bad" title="${tr("先点「改标签」补齐缺失项")}">${tr("需先修正 · 不入库")}</span>`;
  }
  if (it.conflict === "exists") {
    if (it.verdict === "replace") return `<span class="org-badge ok">${tr("建议覆盖 · 未开放")}</span>`;
    if (it.verdict === "skip_unknown") return `<span class="org-badge warn">${tr("跳过 · 目标音质未知")}</span>`;
    if (it.verdict === "skip_lower") return `<span class="org-badge warn">${tr("跳过 · 已有更好版本")}</span>`;
    if (it.verdict === "skip") return `<span class="org-badge warn">${tr("跳过 · 不覆盖")}</span>`;
    return `<span class="org-badge warn">${tr("同名已存在")}</span>`;
  }
  if (it.conflict === "dup") return `<span class="org-badge bad">${tr("批内重复")}</span>`;
  if (it.conflict === "unknown") return `<span class="org-badge bad">${tr("需先修正 · 不入库")}</span>`;
  if (it.warn) {
    const why = (it.notes || []).join("；");
    return `<span class="org-badge warn" title="${esc(why)}">${tr("可入库 · 有小瑕疵")}</span>`;
  }
  return `<span class="org-badge ok">${tr("可入库")}</span>`;
}

// 顶部统计文案：单独成函数，手动入库后只换这一行，不用重绘整张表（别的行可能已改过路径）。
function orgPreviewMeta(d, shown) {
  const s = (d && d.summary) || {};
  const n = s.inbox_total == null ? shown : s.inbox_total;
  return `<div class="hint" id="orgPreviewMeta" style="font-size:12.5px">${tr("待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。", {
    n,
    ready: s.ready || 0,
    warned: s.warned || 0,
    uncertain: s.uncertain || 0,
    conflicts: s.conflicts || 0,
  })}</div>`;
}

// 手动入库成功后同步本页状态：从预览数据里去掉这一条，并按后端同一套口径
// 重算数字。否则切左侧文件夹时会用旧数据把已入库的行画回来（看着像没入库）。
function orgDropItem(src, deletedSource) {
  const d = S.orgPreviewData;
  if (!d || !Array.isArray(d.items)) return;
  d.items = d.items.filter(x => x.src !== src);
  const s = d.summary || (d.summary = {});
  let ready = 0, warned = 0, uncertain = 0, conflicts = 0;
  for (const it of d.items) {
    if (it.conflict === "unknown") uncertain++;
    else if (it.conflict === "exists" || it.conflict === "dup") conflicts++;
    else if ((it.notes || []).length || it.dir_hint) warned++;
    else ready++;
  }
  s.total = d.items.length;
  s.ready = ready; s.warned = warned; s.uncertain = uncertain; s.conflicts = conflicts;
  // 只有真的删了源文件，待整理目录里的总数才少一首；保留源文件时它下次还会出现。
  if (deletedSource && s.inbox_total != null) s.inbox_total = Math.max(0, s.inbox_total - 1);
  const meta = $("#orgPreviewMeta");
  if (meta) meta.outerHTML = orgPreviewMeta(d, MLD.tools.toolFilteredItems(d, "organize").length);
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
function orgAlbumKey(it) {
  const dir = (it.dir || "").replace(/\\/g, "/");
  if (dir) return dir;
  const dst = (it.dst || "").replace(/\\/g, "/");
  const cut = dst.lastIndexOf("/");
  return cut > 0 ? dst.slice(0, cut) : tr("（未识别目录）");
}

function orgAlbumLabel(it) {
  if (it.album) return it.album;
  const dir = orgAlbumKey(it).replace(/\\/g, "/");
  const name = dir.split("/").filter(Boolean).pop();
  return name || tr("（未识别目录）");
}

// 只自动/批量处理「目标路径可算、不会覆盖同名」的行；缺标签和冲突留给人工。
function orgCanPlace(it) {
  if (it.blocked || it.conflict === "unknown" || it.conflict === "dup" || it.conflict === "exists") return false;
  return true;
}

/* 整理预览：表单快照、过期标记、预览请求、判定徽标与行内状态更新。 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, {
  orgFormSnapshot, jobFailText, orgMarkPreviewStale, orgClearPreviewStale,
  previewOrganize, orgBadge, orgPreviewMeta, orgDropItem, orgAlbumKey,
  orgAlbumLabel, orgCanPlace,
});
})(window.MLD = window.MLD || {});
