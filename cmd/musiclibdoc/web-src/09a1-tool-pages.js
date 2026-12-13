(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
// fillOrgForm 在类别表分段里，晚于本段之前的 09a 已先加载。
const { fillOrgForm } = MLD.tools;

/* ---------------- 待整理工作台 ----------------
 * 自动整理 / CUE 分割从设置抽屉搬到左侧「待整理」下，各自一个页面：
 * 左侧列出结果按源目录分组的文件夹，右侧顶部是操作按钮，下面是所选文件夹的列表。
 */
const TOOL_PAGES = {
  organize: {
    title: tr("待整理"),
    sub: tr("待整理目录里的歌曲按标签算出目标路径，预览确认后再入库；参数在设置里。"),
  },
  cue: {
    title: tr("CUE 分割"),
    sub: tr("扫描待整理目录里的整轨 + .cue，切成逐轨 FLAC 后再去自动整理入库。"),
  },
  intake: {
    title: tr("最近入库"),
    sub: tr("自动整理刚放进库里、还没确认的曲目：左边选一条，右边改路径或标签，确认无误点标记。"),
  },
};

function openToolPage(name) {
  const meta = TOOL_PAGES[name];
  if (!meta) return;
  S.toolPage = name;
  document.body.classList.add("tool-mode");
  $("#mainView").classList.add("hidden");
  $("#toolView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.add("hidden");
  $("#mainSearch").classList.add("hidden");
  const pf = $("#pageFoot");
  if (pf) pf.classList.add("hidden");
  $("#tree").classList.add("hidden");
  $("#toolTree").classList.remove("hidden");
  $$("#sideTabs .side-tab, #toolTabs .side-tab").forEach(b => b.classList.remove("active"));
  $$(".side-tab[data-tool]").forEach(b => b.classList.toggle("active", b.getAttribute("data-tool") === name));
  $("#toolTitle").textContent = meta.title;
  $("#toolSub").textContent = meta.sub;
  const org = name === "organize";
  const cue = name === "cue";
  const intake = name === "intake";
  $("#toolOrganize").classList.toggle("hidden", !org);
  $("#toolCue").classList.toggle("hidden", !cue);
  $("#toolIntake").classList.toggle("hidden", !intake);
  $("#btnToolCfg").classList.toggle("hidden", !org);
  $("#btnOrgPreview").classList.toggle("hidden", !org);
  $("#btnOrgRun").classList.toggle("hidden", !org);
  $("#btnCueScan").classList.toggle("hidden", !cue);
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.classList.toggle("hidden", !intake);
  if (intake) MLD.intake.initIntakeTool();
  else if (org) initOrganizeTool();
  else initCueTool();
}

function closeToolPage() {
  if (!S.toolPage) return;
  S.toolPage = null;
  document.body.classList.remove("tool-mode");
  $("#toolView").classList.add("hidden");
  $("#mainView").classList.remove("hidden");
  const toolbar = document.querySelector(".toolbar.menu");
  if (toolbar) toolbar.classList.remove("hidden");
  $("#toolTree").classList.add("hidden");
  $("#tree").classList.remove("hidden");
  $$(".side-tab[data-tool]").forEach(b => b.classList.remove("active"));
  MLD.main.renderMain();
}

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

/* 待整理工作台：页面切换、初始化与按源目录分组。 */
Object.assign(MLD.tools, {
  openToolPage, closeToolPage, initOrganizeTool, initCueTool,
  toolPathOf, toolFolderLabel, toolFilteredItems, currentToolFolder,
  setToolFolder, renderToolFolders,
});
})(window.MLD = window.MLD || {});
