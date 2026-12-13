/* ---------------- 地区类别表 ----------------
 * 用户的理解方式：库里那层文件夹叫「中文」，那「中文」这一类就是华语；
 * 而 CN / TW 的歌手算华语。所以把 categories（类别）/ dirs（类别→文件夹名）/
 * map（国家码→类别）三份配置合成一张表，一行就是「类别 | 库里文件夹叫 | 国家码」。
 */
let catDirRows = [];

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
  if (!catDirRows.length) catDirRows = catDirSeedRows();
  const head = `<div class="catdir-row catdir-head"><span>${tr("地区类别")}</span><span>${tr("库里该类的文件夹叫什么")}</span><span>${tr("哪些国家码算这一类")}</span><span></span></div>`;
  const body = catDirRows.map((r, i) => `<div class="catdir-row">
      <input type="text" data-i="${i}" data-k="cat" value="${escapeAttr(r.cat)}" placeholder="${tr("新类别")}">
      <input type="text" data-i="${i}" data-k="dir" value="${escapeAttr(r.dir)}" list="orgCatDirList" placeholder="${tr("选库里文件夹")}">
      <input type="text" data-i="${i}" data-k="codes" value="${escapeAttr(r.codes)}" placeholder="${tr("如 CN,HK")}">
      <button class="mini catdir-del" data-i="${i}" title="${tr("删掉这一类")}">${tr("删除")}</button>
    </div>`).join("");
  const hint = `<div class="catdir-hint">${tr("保存后这张表就是唯一依据：之后版本新增的内置国家码不会自动补回，需要时请手工加一行。")}</div>`;
  box.innerHTML = head + body + hint;
}

// 行内编辑直接写回 catDirRows，保存时统一收集，不用逐行读 DOM。
function bindCatDirRows() {
  const box = $("#orgCatDirRows");
  if (!box || box.dataset.bound) return;
  box.dataset.bound = "1";
  box.addEventListener("input", (e) => {
    const t = e.target;
    const i = Number(t.getAttribute("data-i"));
    const k = t.getAttribute("data-k");
    if (!k || !catDirRows[i]) return;
    catDirRows[i][k] = t.value;
  });
  box.addEventListener("click", (e) => {
    if (!e.target.classList.contains("catdir-del")) return;
    const i = Number(e.target.getAttribute("data-i"));
    catDirRows.splice(i, 1);
    renderCatDirRows();
  });
}

/* 表 → 配置：类别名同时补进分类规则（没有关键词也留着，好让扫描去认库里已有的目录）。 */
function orgCategoryTablePayload() {
  const dirs = {};
  const map = {};
  const cats = [];
  catDirRows.forEach((r) => {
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
  const rules = parseCategoryLines($("#cfgOrgCategories") ? $("#cfgOrgCategories").value : "");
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
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  catDirRows = catDirRowsFromConfig(og);
  renderCatDirRows();
  loadCatDirCandidates();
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
  if (intake) initIntakeTool();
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
  renderMain();
}

async function initOrganizeTool() {
  if (!S.config || S.configLoadFailed) {
    try {
      S.config = await api("/api/config");
      S.configLoadFailed = false;
    } catch (e) { /* 读不到配置时保持上一次回填的值，避免把表单清空 */ }
  }
  fillOrgForm(S.config || {});
  loadOrgStyle(false);
  loadRegions(false);
  renderToolFolders();
  // 整理完成或自动入库后缓存会标过期；不能再无条件复用旧预览，
  // 否则默认删源时旧行还在，点「入库」只会报「源文件不存在」。
  if (S.orgPreviewData && !S.orgPreviewStale) renderOrganizePreview(S.orgPreviewData);
  else previewOrganize();
}

function initCueTool() {
  renderToolFolders();
  if (S.cueData) renderCueList(S.cueData);
  else scanCue();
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
  if (name === "intake") { renderIntakeList(); return; }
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
  drawerOpen = open;
  // 抽屉关闭后停止「任务进行中」的按钮状态轮询和目录体检轮询。
  if (!open) {
    if (cacheBusyTimer) { clearTimeout(cacheBusyTimer); cacheBusyTimer = null; }
    stopDirProbeTimer();
  }
  document.documentElement.classList.toggle("drawer-open", open);
  document.body.classList.toggle("drawer-open", open);
  if (open && !wasOpen) {
    // 只给 body 加 overflow:hidden 时，桌面端右侧仍能拖动 html 的滚动条。
    // 固定 body 并记住原滚动位置，关闭时无跳动地恢复。
    drawerScrollY = window.scrollY || 0;
    document.body.style.top = `-${drawerScrollY}px`;
    // openDrawer 里的首次加载发生在抽屉真正打开之前，当时会被
    // drawerOpen=false 过滤掉；这里补一次，让进行中的体检继续轮询。
    // 只有当前停在「目录设置」页才需要请求，避免打开别的标签也多一次调用。
    if (cacheSectionVisible()) loadDirProbe();
    // 同理：封面缓存按钮的「任务进行中」轮询也要求 drawerOpen=true，
    // 首次打开时那次 loadCacheInfo 不会起轮询，这里必须重新拉一次，
    // 否则有扫描/下载在跑时按钮会一直卡在禁用态，直到切标签或重开抽屉。
    if (cacheSectionVisible()) loadCacheInfo();
  } else if (!open && wasOpen) {
    document.body.style.top = "";
    window.scrollTo(0, drawerScrollY);
  }
}

function closeDrawer() {
  setDrawerOpen(false);
}

/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: tr("正常"), cls: "ok" },
  empty: { text: tr("无结果"), cls: "warn" },
  degraded: { text: tr("被风控降级"), cls: "bad" },
  down: { text: tr("不可用"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = `<span class="muted">${tr("尚未检测")}</span>`; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(trApiItem({ code: s.message_code, params: s.message_params, message: s.message }))}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在请求三个源…")}</span>`;
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(tr("体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}", {
        netease: sample.netease || 0,
        qq: sample.qq || 0,
        status: sample.qq_lyric ? tr("正常") : tr("失败"),
      }));
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("检测失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

/* Cookie 保存状态：GET 不回显明文，只回传是否已保存 + 字符数 */
function renderCookieSaved() {
  const c = (S.config || {}).cookies || {};
  const set = c.set || {}, sizes = c.len || {};
  [["Netease", "netease", "MUSIC_U=...; __csrf=...; os=pc"],
   ["Qq", "qq", "uin=...; qm_keyst=...; qqmusic_key=..."]].forEach(([suffix, key, sample]) => {
    const badge = $("#ckSaved" + suffix);
    const input = $("#cfgCookie" + suffix);
    const btn = $("#ckClear" + suffix);
    const on = !!set[key + "_set"];
    const n = Number(sizes[key]) || 0;
    if (badge) {
      badge.className = "ck-saved " + (on ? "on" : "off");
      badge.textContent = on ? tr("✓ 已保存（{n} 字符，明文不回显）", { n }) : tr("未保存");
    }
    if (input) input.placeholder = on ? tr("留空 = 沿用已保存的 Cookie；粘贴新值可覆盖") : sample;
    if (btn) {
      btn.style.display = on ? "" : "none";
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }
  });
}

/* 失效的 Cookie 需要显式清除：留空保存是「保留」语义，清空输入框并不会删除 */
async function clearCookie(platform, suffix, btn) {
  if (btn && btn.dataset.armed !== "1") {
    btn.dataset.armed = "1";
    btn.classList.add("armed");
    btn.textContent = tr("再点一次确认清除");
    setTimeout(() => {
      if (!btn.isConnected) return;
      btn.dataset.armed = "";
      btn.classList.remove("armed");
      btn.textContent = tr("清除已保存");
    }, 4000);
    return;
  }
  const label = platform === "netease" ? tr("网易云") : tr("QQ 音乐");
  try {
    await api("/api/config", { method: "POST", body: JSON.stringify({ cookies: { clear: [platform] } }) });
  } catch (e) {
    toast(tr("清除失败：{error}", { error: e.message || "" }), "err");
    return;
  }
  // 提交已成功，回读失败不能再报「清除失败」——否则用户会以为没清掉而重复操作。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  const input = $("#cfgCookie" + suffix);
  if (input) input.value = "";
  renderCookieSaved();
  invalidateCookieState(suffix);
  toast(readbackErr
    ? tr("{label} Cookie 已清除，但回读配置失败，请刷新页面确认", { label })
    : tr("{label} Cookie 已清除，该平台将退回匿名访问", { label }), readbackErr ? "warn" : "ok");
}

/* Cookie 登录态检测 */
const COOKIE_STATE = {
  ok: { text: tr("有效"), cls: "ok" },
  bad: { text: tr("失效"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unset: { text: tr("未填写"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

function renderCookieState(suffix, d) {
  const box = $("#cookieState" + suffix);
  if (!box) return;
  if (!d) {
    box.innerHTML = `<span class="muted">${tr("未检测")}</span>`;
    return;
  }
  const st = COOKIE_STATE[d.state] || COOKIE_STATE.unknown;
  const when = d.ts ? new Date(d.ts * 1000).toLocaleTimeString() : "";
  box.innerHTML = `<span class="src-tag ${st.cls}">${st.text}</span>` +
    `<span class="src-msg">${esc(trApiItem({ code: d.message_code, params: d.message_params, message: d.message }))}</span>` +
    (when ? `<span class="src-time">${esc(when)}</span>` : "");
}

let cookieCheckTimer = 0;
let cookieCheckSeq = 0;

function invalidateCookieState(suffix) {
  cookieCheckSeq++;
  clearTimeout(cookieCheckTimer);
  renderCookieState(suffix, null);
}

function scheduleCookieCheck() {
  clearTimeout(cookieCheckTimer);
  cookieCheckTimer = setTimeout(checkCookies, 500);
}

async function checkCookies() {
  clearTimeout(cookieCheckTimer);
  const seq = ++cookieCheckSeq;
  const net = $("#cfgCookieNetease").value.trim();
  const qq = $("#cfgCookieQq").value.trim();
  const payload = {};
  // 输入框为空时不要传空串：后端会沿用 config.json 里已保存的 Cookie。
  // 保存后输入框不回显明文，若把空串传过去，检测会误报「未填写」，
  // 让人误以为 Cookie 没保存上。只有粘贴了新值才用它做临时检测。
  if (net) payload.netease = net;
  if (qq) payload.qq = qq;
  ["Netease", "Qq"].forEach(k => {
    const box = $("#cookieState" + k);
    if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在检测登录态…")}</span>`;
  });
  try {
    const d = await api("/api/cookie/check", {
      method: "POST", body: JSON.stringify(payload)
    });
    if (seq !== cookieCheckSeq) return;
    renderCookieState("Netease", d.netease);
    renderCookieState("Qq", d.qq);
  } catch (e) {
    if (seq !== cookieCheckSeq) return;
    ["Netease", "Qq"].forEach(k => {
      const box = $("#cookieState" + k);
      if (box) box.innerHTML = `<span class="src-tag bad">${tr("失败")}</span><span class="src-msg">${esc(e.message)}</span>`;
    });
  }
}


/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
function renderNet(d) {
  const box = $("#netResult");
  if (!box) return;
  const rows = d.rows || [];
  const cell = (o, okText) => {
    if (!o) return '<span class="muted">—</span>';
    return o.ok ? `<span class="ok">${okText} ${o.ms}ms</span>` : `<span class="bad">${esc((o.err || tr("失败")).slice(0, 46))}</span>`;
  };
  box.innerHTML = `<div class="hint" style="margin-bottom:10px">${esc(trApiItem({ code: d.verdict_code, params: d.verdict_params, message: d.verdict }))}</div>
    <table class="net-table"><thead><tr>
      <th>${tr("域名")}</th><th>IPv4</th><th>TCP4</th><th>TLS4</th><th>TCP6</th><th>HTTPS</th>
    </tr></thead><tbody>${rows.map(r => `<tr>
      <td>${esc(r.host)}</td>
      <td class="muted">${esc((r.ipv4 || []).join(", ").slice(0, 40))}</td>
      <td>${cell(r.tcp4, tr("通"))}</td>
      <td>${cell(r.tls4, tr("握手"))}</td>
      <td>${cell(r.tcp6, tr("通"))}</td>
      <td>${cell(r.http, "HTTP")}</td>
    </tr>`).join("")}</tbody></table>`;
}

async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在分层探测各域名（最多约 20 秒）…")}</span>`;
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("诊断失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

async function lookupArtistAliases() {
  const btn = $("#btnArtistLookup");
  const info = $("#artistLookupInfo");
  if (!btn || !info) return;
  btn.disabled = true;
  btn.textContent = tr("查询中…");
  info.innerHTML = `<span class="muted">${tr("正在逐个查询网易云歌手搜索，歌手多时需要一会儿…")}</span>`;
  try {
    // 联网查询最多 120 秒，改为后台任务避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(api("/api/artist-aliases/suggest", { method: "POST", body: "{}" }), tr("联网查询歌手别名"));
    if (d.__error__) throw new Error(d.__error__);
    const box = $("#cfgArtistAliases");
    const existing = new Set(box.value.split("\n").map(s => s.trim()).filter(Boolean));
    const add = [];
    (d.groups || []).forEach(g => (g.lines || []).forEach(line => {
      if (!existing.has(line)) { existing.add(line); add.push(line); }
    }));
    if (add.length) {
      box.value = (box.value.trim() ? box.value.trim() + "\n" : "") + add.join("\n");
    }
    const extra = d.truncated ? tr("；另有 {n} 位歌手未查询，可分批处理", { n: d.truncated }) : "";
    const firstErr = apiErrTexts(d, 1)[0] || "";
    const errText = firstErr ? tr("；首个错误：{error}", { error: firstErr }) : "";
    const note = trApiItem({ error_code: d.note_code, error_params: d.note_params, error: d.note });
    info.innerHTML = `<span class="${add.length ? "ok" : "muted"}">${esc(note)}${extra}${esc(errText)}。${add.length ? tr("已填入 {n} 条别名草稿，确认无误后点「保存设置」，再重新扫描音乐库。", { n: add.length }) : tr("没有新的可确定别名。")}</span>`;
  } catch (e) {
    info.innerHTML = `<span class="bad">${tr("查询失败：{error}", { error: esc(e.message) })}</span><br><button class="btn small ghost" id="aliasRetry">${tr("重试查询")}</button>`;
    const retry = $("#aliasRetry");
    if (retry) retry.addEventListener("click", lookupArtistAliases);
  } finally {
    btn.disabled = false;
    btn.textContent = tr("开始查询");
  }
}

/* ---------------- CUE 处理：整轨 → 分轨；一轨一文件 → 补标签 + 改名 ----------------
 * 单 FILE 的 cue 是整轨，按时间点摊开；
 * 多 FILE 的 cue（一轨一个文件）本来就分好了，只按 cue 补标签、改名，文件留在原地，
 * 之后统一走「预览整理」按标签入库。
 */
async function scanCue() {
  const body = $("#cueBody");
  const btn = $("#btnCueScan");
  S.cueData = null;
  renderToolFolders();
  if (body) body.innerHTML = `<div class="hint">${tr("正在扫描待整理目录里的 cue…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("扫描中…"); }
  try {
    const d = await api("/api/cue/list");
    renderCueList(d);
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("扫描失败"))}</div>`;
    S.cueData = { items: [], failed: true };
    renderToolFolders();
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("扫描待整理目录"); }
  }
}

function renderCueList(d) {
  const body = $("#cueBody");
  if (!body) return;
  S.cueData = d;
  const all = d.items || [];
  renderToolFolders();
  const items = toolFilteredItems(d, "cue");
  if (!all.length) {
    body.innerHTML = tr("待整理目录里没有 .cue。把「整轨音频 + 同名 cue」放进待整理目录后再扫描。");
    return;
  }
  if (!items.length) {
    body.innerHTML = tr("这个文件夹里没有可处理的 .cue。");
    return;
  }
  let html = '';
  for (const it of items) {
    if (it.error) {
      html += `<div class="hint" style="color:#a8720a">⚠ ${esc(it.name)}：${esc(trApiItem(it))}</div>`;
      continue;
    }
    if (it.mode === "tag") {
      // 一轨一个文件：不分割，补标签 + 改名，原地不动。
      html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
        `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ` +
        `<span style="color:#2f6b2f">${tr("一轨一个文件，不需要分割")}</span></div>` +
        `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
        `<button class="mini" data-cuetag="${esc(it.cue)}">${tr("补标签 + 改名")}</button>` +
        `<span class="hint org-res"></span></div>`;
      continue;
    }
    const audio = (it.audio || "").replace(/\\/g, "/").split("/").pop();
    html += `<div class="hint" style="margin-top:8px">${esc(it.name)} · ${esc(it.album || "")}` +
      `${it.artist ? " / " + esc(it.artist) : ""} · <b>${it.tracks}</b> ${tr("轨")} · ${tr("整轨 {audio}", { audio: esc(audio) })}</div>` +
      `<div style="display:flex;gap:8px;align-items:center;margin:4px 0 0">` +
      `<input class="org-dst cue-out" spellcheck="false" style="flex:1" value="${esc(it.out_dir || "")}" title="${tr("输出目录")}">` +
      `<button class="mini" data-cuesplit="${esc(it.cue)}" data-cueaudio="${esc(it.audio)}">${tr("分割")}</button>` +
      `<span class="hint org-res"></span></div>`;
  }
  body.innerHTML = html;
}

async function tagCue(btn) {
  const cue = btn.getAttribute("data-cuetag");
  const row = btn.parentElement;
  const res = row ? row.querySelector(".org-res") : null;
  btn.disabled = true;
  btn.textContent = tr("处理中…");
  if (res) res.textContent = tr("正在按 cue 写标签并改名，进度看顶部任务条");
  try {
    const r = await api("/api/cue/tag", {
      method: "POST",
      body: JSON.stringify({ cue }),
    });
    if (res) res.textContent = tr("已开始，文件留在原目录，补完去点「预览整理」入库");
    watchJob(r.job, false, (j) => {
      // 失败/取消不再说「结束，去入库」：那会引导用户去整理一批没写好标签的文件。
      if (res) res.textContent = j.status === "done"
        ? tr("补标签 + 改名结束：去点「预览整理」按标签入库")
        : jobFailText(j, tr("补标签 + 改名"));
      scanCue();
    });
  } catch (e) {
    btn.disabled = false;
    btn.textContent = tr("补标签 + 改名");
    if (res) res.textContent = e.message || tr("处理失败");
  }
}

async function splitCue(btn, resume) {
  const cue = btn.getAttribute("data-cuesplit");
  const audio = btn.getAttribute("data-cueaudio");
  const row = btn.parentElement;
  const input = row ? row.querySelector(".cue-out") : null;
  const res = row ? row.querySelector(".org-res") : null;
  const out = input ? input.value.trim() : "";
  btn.disabled = true;
  btn.textContent = resume ? tr("续切中…") : tr("分割中…");
  if (res) res.textContent = resume ? tr("正在续切，已存在的同名分轨会跳过") : tr("正在切分，进度看顶部任务条");
  try {
    const r = await api("/api/cue/split", {
      method: "POST",
      body: JSON.stringify({ cue, audio, out_dir: out, resume: !!resume }),
    });
    if (res) res.textContent = tr("已开始，切完会在待整理目录里出现分轨文件");
    watchJob(r.job, false, (j) => {
      // 上次切到一半中断时，输出目录里会留下同名分轨；切分任务会带
      // cue_target_exists 错误码结束，这里给一次「续切」机会。
      if (!resume && j.status === "error" && String(j.message_code || "") === "cue_target_exists") {
        if (res) res.textContent = tr("目录里已有上次切出的分轨");
        btn.disabled = false;
        btn.textContent = tr("分割");
        if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
          return splitCue(btn, true);
        }
        if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
        scanCue();
        return;
      }
      if (res) res.textContent = j.status === "done"
        ? tr("切分结束：去点「预览整理」按标签入库")
        : jobFailText(j, resume ? tr("续切") : tr("切分")) + tr("（残缺分轨可先清掉再重切）");
      scanCue();
    });
  } catch (e) {
    const msg = e && e.message ? e.message : "";
    // 同步预检失败时同样按错误码判断，不依赖中文文案。
    if (!resume && e && e.code === "cue_target_exists") {
      btn.disabled = false;
      btn.textContent = tr("分割");
      if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
        return splitCue(btn, true);
      }
      if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
      return;
    }
    btn.disabled = false;
    btn.textContent = tr("分割");
    if (res) res.textContent = msg || tr("分割失败");
  }
}

