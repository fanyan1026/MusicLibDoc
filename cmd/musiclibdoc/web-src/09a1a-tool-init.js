/*
 * @export tools: currentToolFolder, initCueTool, initOrganizeTool, renderToolFolders, setToolFolder, toolFilteredItems, toolFolderLabel, toolPathOf
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr
 * @import intake: renderIntakeList
 * @import organize: previewOrganize, renderOrganizePreview
 * @import regions: loadOrgStyle, loadRegions
 * @import services: renderCueList, scanCue
 * @import tools: fillOrgForm
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
const { fillOrgForm } = MLD.tools;

/* 各工具页初始化与「按源目录分组」的文件夹列表。
   页面开合在 09a1 里，本段加载在其后。 */
async function initOrganizeTool() {
  if (!S.config || S.configLoadFailed) {
    try {
      S.config = await api("/api/config");
      S.configLoadFailed = false;
    } catch (e) { /* 读不到配置时保持上一次回填的值，避免把表单清空 */ }
  }
  fillOrgForm(S.config || {});
  MLD.regions.loadOrgStyle(false);
  MLD.regions.loadRegions(false);
  renderToolFolders();
  // 整理完成或自动入库后缓存会标过期；不能再无条件复用旧预览，
  // 否则默认删源时旧行还在，点「入库」只会报「源文件不存在」。
  if (S.orgPreviewData && !S.orgPreviewStale) MLD.organize.renderOrganizePreview(S.orgPreviewData);
  else MLD.organize.previewOrganize();
}

function initCueTool() {
  renderToolFolders();
  if (S.cueData) MLD.services.renderCueList(S.cueData);
  else MLD.services.scanCue();
}

// 结果按「源文件所在目录」分组：组织整理看 src，CUE 看 cue 文件本身。
function toolPathOf(it, name) {
  const p = name === "organize" ? (it.src || "") : (it.cue || "");
  const t = p.replace(/\\/g, "/");
  const i = t.lastIndexOf("/");
  return i > 0 ? t.slice(0, i) : t;
}

function toolFolderLabel(p) {
  const t = (p || "").replace(/\\/g, "/");
  return t.slice(t.lastIndexOf("/") + 1) || t || tr("待整理根目录");
}

function toolFilteredItems(data, name) {
  const items = (data && data.items) ? data.items : [];
  const folder = currentToolFolder(name);
  if (!folder) return items;
  return items.filter(it => toolPathOf(it, name) === folder);
}

// 每个工具各自记住选中的文件夹：切到另一个工具再切回来，筛选不会串。
function currentToolFolder(name) {
  const key = name || S.toolPage;
  return (S.toolFolders && S.toolFolders[key]) || "";
}

function setToolFolder(name, folder) {
  if (!S.toolFolders) S.toolFolders = { organize: "", cue: "" };
  S.toolFolders[name] = folder || "";
}

function renderToolFolders() {
  const box = $("#toolTree");
  if (!box) return;
  const name = S.toolPage;
  if (!name) { box.innerHTML = ""; return; }
  if (name === "intake") { MLD.intake.renderIntakeList(); return; }
  const data = name === "organize" ? S.orgPreviewData : S.cueData;
  if (!data) {
    box.innerHTML = `<div class="empty">${name === "organize" ? tr("正在读取待整理目录…") : tr("正在扫描 .cue…")}</div>`;
    return;
  }
  if (data.failed) {
    box.innerHTML = `<div class="empty">${name === "organize"
      ? tr("读取失败：检查「整理设置」里的待整理目录与目标库路径。")
      : tr("扫描失败：检查待整理目录是否可读。")}</div>`;
    return;
  }
  const items = (data.items || []).filter(it => name === "organize" || !it.error);
  if (!items.length) {
    box.innerHTML = `<div class="empty">${tr("待整理目录里还没有可处理的内容。")}</div>`;
    return;
  }
  const counts = new Map();
  for (const it of items) {
    const k = toolPathOf(it, name);
    counts.set(k, (counts.get(k) || 0) + 1);
  }
  const folder = currentToolFolder(name);
  let html = `<button class="tool-folder${folder ? "" : " active"}" data-folder="">${tr("全部")}<span class="n">${items.length}</span></button>`;
  Array.from(counts.keys()).sort((a, b) => a.localeCompare(b, "zh")).forEach(k => {
    html += `<button class="tool-folder${folder === k ? " active" : ""}" data-folder="${esc(k)}" title="${esc(k)}">` +
      `${esc(toolFolderLabel(k))}<span class="n">${counts.get(k)}</span></button>`;
  });
  box.innerHTML = html;
}

/* 待整理工作台：各页面初始化与按源目录分组。 */
Object.assign(MLD.tools, {
  initOrganizeTool, initCueTool,
  toolPathOf, toolFolderLabel, toolFilteredItems, currentToolFolder,
  setToolFolder, renderToolFolders,
});
})(window.MLD = window.MLD || {});
