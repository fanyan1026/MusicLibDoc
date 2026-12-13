(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
/* ---------------- 地区类别表 ----------------
 * 用户的理解方式：库里那层文件夹叫「中文」，那「中文」这一类就是华语；
 * 而 CN / TW 的歌手算华语。所以把 categories（类别）/ dirs（类别→文件夹名）/
 * map（国家码→类别）三份配置合成一张表，一行就是「类别 | 库里文件夹叫 | 国家码」。
 */

// 内置四类与它们默认认的国家码：欧美 / 其它 不填也能用，用户要改就覆盖。
const BUILTIN_CAT_CODES = {
  "华语": ["CN", "HK", "TW", "MO"],
  // SG / MY / ID / TH / PH / VN 等不是按国家定类，而是看歌手是不是中文名，
  // 所以不写进内置码表：写在表里会把当地英文歌手也硬塞成华语。

  "日韩": ["JP", "KR", "KP"],
  "欧美": ["US", "GB", "CA", "AU", "NZ", "IE", "FR", "DE", "IT", "ES", "PT", "NL",
    "BE", "CH", "AT", "SE", "NO", "DK", "FI", "PL", "RU", "GR", "CZ",
    "TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
    "BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA", "GT", "SV", "HN", "NI", "TT"],
  "其它": [],
};
const BUILTIN_CATS = ["华语", "日韩", "欧美", "其它"];
// 这些地区本地也出中文歌手：不按国家定类，按歌手名是不是中文来判，
// 所以从「华语」那一列里剔掉，免得把当地的英文歌手也塞成华语。
const MULTI_LANG_CODES = ["SG", "MY", "ID", "TH", "PH", "VN", "MM", "KH", "LA", "BN"];

// 没有任何配置时的四行底稿，让打开设置就能照着填。
function catDirSeedRows() {
  return BUILTIN_CATS.map(cat => ({
    cat: cat,
    dir: "",
    codes: (BUILTIN_CAT_CODES[cat] || []).join(","),
  }));
}

function catDirRowsFromConfig(og) {
  const rg = (og && og.regions) || {};
  const dirs = rg.dirs || {};
  const map = rg.map || {};
  // 只有用户还没明确保存过这张表时才展示内置码。保存过一次后，表格就是唯一依据：
  // 清空某行的国家码不能被内置码重新填回来，否则用户永远删不掉。
  const mapExplicit = rg.map_explicit === true;
  const order = [];
  const seen = {};
  const push = (c) => {
    c = String(c || "").trim();
    if (!c || seen[c]) return;
    seen[c] = true;
    order.push(c);
  };
  (og.categories || []).forEach(x => push(x && x.dir));
  Object.keys(dirs).sort().forEach(push);
  Object.keys(map).forEach(k => push(map[k]));
  // 内置四类始终在表里：用户不用自己加「欧美」「其它」。
  BUILTIN_CATS.forEach(push);
  const codesOf = {};
  Object.keys(map).forEach(k => {
    const c = String(map[k] || "").trim();
    if (!c) return;
    (codesOf[c] = codesOf[c] || []).push(k.toUpperCase());
  });
  return order.map(cat => {
    const own = (codesOf[cat] || []).sort();
    const builtin = mapExplicit ? [] : (BUILTIN_CAT_CODES[cat] || []);
    // 没保存过这张表时，内置码和已存的码合并展示；保存过以后只认已存的码，
    // 这样清空「欧美」的国家码、或删掉自建类别后，刷新不会又长回来。
    let codes = own.length ? Array.from(new Set(own.concat(builtin))).sort() : builtin;
    if (cat === "华语") codes = codes.filter(c => !MULTI_LANG_CODES.includes(c));
    return {
      cat: cat,
      dir: String(dirs[cat] || ""),
      codes: codes.join(","),
    };
  });
}

function renderCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box) return;
  if (!MLD.shared.catDirRows.length) MLD.shared.catDirRows = catDirSeedRows();
  const head = `<div class="catdir-row catdir-head"><span>${tr("地区类别")}</span><span>${tr("库里该类的文件夹叫什么")}</span><span>${tr("哪些国家码算这一类")}</span><span></span></div>`;
  const body = MLD.shared.catDirRows.map((r, i) => `<div class="catdir-row">
      <input type="text" data-i="${i}" data-k="cat" value="${escapeAttr(r.cat)}" placeholder="${tr("新类别")}">
      <input type="text" data-i="${i}" data-k="dir" value="${escapeAttr(r.dir)}" list="orgCatDirList" placeholder="${tr("选库里文件夹")}">
      <input type="text" data-i="${i}" data-k="codes" value="${escapeAttr(r.codes)}" placeholder="${tr("如 CN,HK")}">
      <button class="mini catdir-del" data-i="${i}" title="${tr("删掉这一类")}">${tr("删除")}</button>
    </div>`).join("");
  const hint = `<div class="catdir-hint">${tr("保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。")}</div>`;
  box.innerHTML = head + body + hint;
}

// 行内编辑直接写回 MLD.shared.catDirRows，保存时统一收集，不用逐行读 DOM。
function bindCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.addEventListener("input", (e) => {
    const t = e.target;
    const i = Number(t.getAttribute("data-i"));
    const k = t.getAttribute("data-k");
    if (!k || !MLD.shared.catDirRows[i]) return;
    MLD.shared.catDirRows[i][k] = t.value;
  });
  box.addEventListener("click", (e) => {
    if (!e.target.classList.contains("catdir-del")) return;
    const i = Number(e.target.getAttribute("data-i"));
    MLD.shared.catDirRows.splice(i, 1);
    renderCatDirRows();
  });
}

/* 表 → 配置：类别名同时补进分类规则（没有关键词也留着，好让扫描去认库里已有的目录）。 */
function orgCategoryTablePayload() {
  const dirs = {};
  const map = {};
  const cats = [];
  MLD.shared.catDirRows.forEach((r) => {
    const cat = String(r.cat || "").trim();
    if (!cat) return;
    if (!cats.includes(cat)) cats.push(cat);
    const dir = String(r.dir || "").trim();
    if (dir) dirs[cat] = dir;
    String(r.codes || "").split(/[,，、\s]+/).forEach((c) => {
      c = c.trim().toUpperCase();
      if (c) map[c] = cat;
    });
  });
  const rules = MLD.regions.parseCategoryLines($("#cfgOrgCategories") ? $("#cfgOrgCategories").value : "");
  // 表格是类别清单的唯一依据：删掉一行后，分类规则里同名的旧行也要一起丢弃，
  // 否则下次 catDirRowsFromConfig 会从 categories 把这一行重新画回来。
  const tableRules = rules.filter(x => cats.includes(x.dir));
  cats.forEach((cat) => {
    if (!tableRules.some(x => x.dir === cat)) tableRules.push({ dir: cat });
  });
  return { categories: tableRules, dirs: dirs, map: map };
}

/* 整理表单里「分类层」这一段：预览、执行、保存共用，避免预览用一套、入库用另一套。 */
function orgRegionsPayload() {
  const t = orgCategoryTablePayload();
  return {
    enabled: $("#cfgOrgRegionOn") ? $("#cfgOrgRegionOn").checked : true,
    map: t.map,
    // 这次提交的 map/dirs 是整张表的真实状态：保存后前端不再补内置码。
    map_explicit: true,
    default: $("#cfgOrgRegionDefault") ? $("#cfgOrgRegionDefault").value.trim() : "",
    dirs: t.dirs,
    split: {
      mode: ($("#cfgOrgSplitOn") && !$("#cfgOrgSplitOn").checked)
        ? "off"
        : ($("#cfgOrgSplitMode") ? $("#cfgOrgSplitMode").value : "auto"),
      male: $("#cfgOrgSplitMale") ? $("#cfgOrgSplitMale").value.trim() : "",
      female: $("#cfgOrgSplitFemale") ? $("#cfgOrgSplitFemale").value.trim() : "",
      group: $("#cfgOrgSplitGroup") ? $("#cfgOrgSplitGroup").value.trim() : "",
    },
  };
}

function escapeAttr(s) {
  return String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
}

function fillOrgForm(c) {
  const og = (c && c.organize) || {};
  if ($("#cfgOrgInbox")) $("#cfgOrgInbox").value = og.inbox || "";
  if ($("#cfgOrgRoot")) $("#cfgOrgRoot").value = og.root || "";
  if ($("#cfgOrgTemplate")) $("#cfgOrgTemplate").value = og.template || "";
  if ($("#cfgOrgOverwrite")) $("#cfgOrgOverwrite").value = og.overwrite || "quality";
  if ($("#cfgOrgDeleteSource")) $("#cfgOrgDeleteSource").checked = og.delete_source !== false;
  if ($("#cfgOrgReuseAlbum")) $("#cfgOrgReuseAlbum").checked = og.reuse_album_dir !== false;
  if ($("#cfgOrgAutoIngest")) $("#cfgOrgAutoIngest").checked = !!og.auto_ingest;
  if ($("#cfgOrgVerifyIntegrity")) $("#cfgOrgVerifyIntegrity").checked = og.verify_integrity !== false;
  if ($("#cfgOrgFfmpegPath")) $("#cfgOrgFfmpegPath").value = og.ffmpeg_path || "";
  if ($("#cfgOrgAutoDelay")) {
    const n = Number(og.auto_ingest_delay);
    $("#cfgOrgAutoDelay").value = String(Number.isFinite(n) && n >= 30 ? n : 120);
  }
  // 分类与地区：回填成可读的文本行。用户在库里已经分好的目录不在这里，
  // 这里只展示规则与缓存——两者都只是「新艺人」的落位依据。
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = MLD.regions.categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  MLD.shared.catDirRows = catDirRowsFromConfig(og);
  renderCatDirRows();
  MLD.settings.loadCatDirCandidates();
  const spl = rg.split || {};
  // 老配置只有 enabled：false 视作 off，其余一律按 auto（不强制细分）。
  const splitMode = spl.mode || (spl.enabled === false ? "off" : "auto");
  if ($("#cfgOrgSplitOn")) $("#cfgOrgSplitOn").checked = splitMode !== "off";
  // 下拉只留 auto / on；off 由上面的开关表达，老配置的 off 也要能显示。
  if ($("#cfgOrgSplitMode")) $("#cfgOrgSplitMode").value = splitMode === "on" ? "on" : "auto";
  const splOff = splitMode === "off";
  $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
    .forEach(el => { el.disabled = splOff; });
  if ($("#cfgOrgSplitMale")) $("#cfgOrgSplitMale").value = spl.male || "男歌手";
  if ($("#cfgOrgSplitFemale")) $("#cfgOrgSplitFemale").value = spl.female || "女歌手";
  if ($("#cfgOrgSplitGroup")) $("#cfgOrgSplitGroup").value = spl.group || "组合";
}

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

let drawerScrollY = 0;
function setDrawerOpen(open) {
  const d = $("#drawer");
  if (!d) return;
  const wasOpen = !d.classList.contains("hidden");
  d.classList.toggle("hidden", !open);
  MLD.shared.drawerOpen = open;
  // 抽屉关闭后停止「任务进行中」的按钮状态轮询和目录体检轮询。
  if (!open) {
    if (MLD.shared.cacheBusyTimer) { clearTimeout(MLD.shared.cacheBusyTimer); MLD.shared.cacheBusyTimer = null; }
    MLD.settings.stopDirProbeTimer();
  }
  document.documentElement.classList.toggle("drawer-open", open);
  document.body.classList.toggle("drawer-open", open);
  if (open && !wasOpen) {
    // 只给 body 加 overflow:hidden 时，桌面端右侧仍能拖动 html 的滚动条。
    // 固定 body 并记住原滚动位置，关闭时无跳动地恢复。
    drawerScrollY = window.scrollY || 0;
    document.body.style.top = `-${drawerScrollY}px`;
    // openDrawer 里的首次加载发生在抽屉真正打开之前，当时会被
    // MLD.shared.drawerOpen=false 过滤掉；这里补一次，让进行中的体检继续轮询。
    // 只有当前停在「目录设置」页才需要请求，避免打开别的标签也多一次调用。
    if (MLD.settings.cacheSectionVisible()) MLD.settings.loadDirProbe();
    // 同理：封面缓存按钮的「任务进行中」轮询也要求 MLD.shared.drawerOpen=true，
    // 首次打开时那次 MLD.settings.loadCacheInfo 不会起轮询，这里必须重新拉一次，
    // 否则有扫描/下载在跑时按钮会一直卡在禁用态，直到切标签或重开抽屉。
    if (MLD.settings.cacheSectionVisible()) MLD.settings.loadCacheInfo();
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.tools。 */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, {
  fillOrgForm, openToolPage, closeToolPage, initOrganizeTool,
  initCueTool, renderToolFolders, toolFilteredItems, currentToolFolder,
  orgCategoryTablePayload, orgRegionsPayload, toolFolderLabel,
  setDrawerOpen, closeDrawer, bindCatDirRows, catDirSeedRows,
  renderCatDirRows, setToolFolder, escapeAttr,
});
})(window.MLD = window.MLD || {});
