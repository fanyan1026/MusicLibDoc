(function (MLD) {
const { $ } = MLD.dom;
const { esc, api } = MLD.core;
const { tr } = MLD.i18n;
/* ---------------- 命名风格：预设 + 反推 ---------------- */

let orgStyleCache = null;

async function loadOrgStyle(force) {
  const sel = $("#cfgOrgStyle");
  const body = $("#orgStyleBody");
  if (!sel) return;
  if (orgStyleCache && !force) { fillOrgStyles(sel, orgStyleCache); return; }
  try {
    const d = await api("/api/organize/style");
    orgStyleCache = d;
    fillOrgStyles(sel, d);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function fillOrgStyles(sel, d) {
  const cur = ($("#cfgOrgTemplate") || {}).value || "";
  const presets = d.presets || [];
  sel.innerHTML = `<option value="">${tr("自定义（见下方模板）")}</option>` +
    presets.map((p, i) => `<option value="${i}">${esc(tr(p.name))}</option>`).join("");
  let idx = "";
  for (let i = 0; i < presets.length; i++) {
    if (presets[i].template === cur) { idx = String(i); break; }
  }
  sel.value = idx;
  const body = $("#orgStyleBody");
  if (body && !body.innerHTML.trim()) {
    const tpl = cur || (presets[0] ? presets[0].template : "");
    if (tpl) body.innerHTML = tr("当前模板：{template}", { template: `<code>${esc(tpl)}</code>` });
  }
}

function applyOrgPreset() {
  const sel = $("#cfgOrgStyle");
  const input = $("#cfgOrgTemplate");
  const body = $("#orgStyleBody");
  if (!sel || !input) return;
  const presets = (orgStyleCache || {}).presets || [];
  const i = Number(sel.value);
  if (sel.value === "" || !presets[i]) {
    if (body) body.innerHTML = tr("自定义模板：改下方输入框，用 / 分层，支持 {分类} {专辑艺人} {艺人} {年} {专辑} {碟盘} {曲号:02} {歌名}。");
    return;
  }
  const p = presets[i];
  input.value = p.template;
  if (body) body.innerHTML = `<code>${esc(p.template)}</code><br>${esc(tr(p.note || ""))}`;
}

async function detectOrgStyle() {
  const btn = $("#btnOrgDetect");
  const body = $("#orgStyleBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在统计…"); }
  try {
    await loadOrgStyle(true);
    const d = orgStyleCache || {};
    const g = d.detected;
    if (!g || !g.template) {
      if (body) body.innerHTML = `<span style="color:#a8720a">${tr("曲库里还没有足够路径可参考（至少要有「目录 + 文件」两层）。先扫描一次曲库，或手动选一个预设。")}</span>`;
      return;
    }
    const pct = Math.round((g.ratio || 0) * 100);
    const samples = (g.samples || []).map((x) => `<code>${esc(x)}</code>`).join("<br>");
    if (body) {
      body.innerHTML = tr("已按曲库 {matched}/{total} 条路径（{pct}%）推断：{template}", {
        matched: g.matched, total: g.total, pct, template: `<code>${esc(g.template)}</code>`,
      }) +
        (g.note ? `<div style="color:#a8720a;margin-top:4px">${esc(g.note)}</div>` : "") +
        (samples ? `<div class="muted" style="margin-top:4px;font-size:11.5px">${tr("参考路径：")}<br>${samples}</div>` : "") +
        `<div style="margin-top:6px">${tr("已写入下方模板输入框，核对后再保存设置。要套用它，点「预览整理」看结果。")}</div>`;
    }
    const input = $("#cfgOrgTemplate");
    if (input) input.value = g.template;
    const sel = $("#cfgOrgStyle");
    if (sel) sel.value = "";
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("推断失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("按现有库推断"); }
  }
}


// ---- 分类层：分类规则 + 地区缓存 ----
// 规则用文本行编辑：每行「目录 | 关键词,关键词 | 字形」。
// 后两段可以省；字形只认 han / kana / hangul / latin。
const orgScripts = ["han", "kana", "hangul", "latin"];

function parseCategoryLines(text) {
  const out = [];
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const parts = t.split("|").map((x) => x.trim());
    const dir = parts[0] || "";
    if (!dir) return;
    const rule = { dir: dir };
    const kws = (parts[1] || "").split(/[,，、]/).map((x) => x.trim()).filter(Boolean);
    if (kws.length) rule.keywords = kws;
    const script = (parts[2] || "").toLowerCase();
    if (orgScripts.includes(script)) rule.script = script;
    out.push(rule);
  });
  return out;
}

function categoryLines(cats) {
  return (cats || []).map((c) => {
    const dir = c.dir || "";
    const kw = (c.keywords || []).join(",");
    const sc = c.script || "";
    if (!kw && !sc) return dir;
    return dir + " | " + kw + " | " + sc;
  }).join("\n");
}

function parseRegionLines(text) {
  const m = {};
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const i = t.search(/\s/);
    if (i < 0) return;
    const code = t.slice(0, i).trim().toUpperCase();
    const dir = t.slice(i + 1).trim();
    if (code && dir) m[code] = dir;
  });
  return m;
}

function regionLines(map) {
  return Object.keys(map || {}).sort().map((k) => k + " " + map[k]).join("\n");
}

// 地区缓存单独存一份，避免每次打开设置都请求。
let orgRegionsCache = null;

async function loadRegions(force) {
  const body = $("#orgRegionBody");
  if (!body) return;
  if (orgRegionsCache && !force) { renderRegions(orgRegionsCache); return; }
  try {
    const d = await api("/api/artist-regions");
    orgRegionsCache = d;
    renderRegions(d);
  } catch (e) {
    body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("读取失败"))}</span>`;
  }
}

function renderRegions(d) {
  const body = $("#orgRegionBody");
  if (!body || !d) return;
  const total = d.total || 0;
  if (!total) {
    body.innerHTML = tr("还没有识别结果。点「识别歌手地区」，会挑一批库里没有分类的艺人去查（每个约一秒），结果存在 {path}。", { path: "<code>data/artist_region.json</code>" });
    return;
  }
  const items = d.items || [];
  const unmapped = d.unmapped || 0;
  const builtin = d.builtin || 0;
  const cats = d.cats || [];
  if (!items.length) {
    body.innerHTML = tr("库里没有需要人工确认的艺人。内置清单 {builtin} 条只在后台参与匹配，不在这里展示。", { builtin }) +
      `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("点「识别歌手地区」会补查库里还没分类的艺人；查到的结果会出现在这里。")}</div>`;
    return;
  }
  const rows = items.slice(0, 500).map((it) => {
    // 下拉本身已经显示「类别（目录）」，这里只在细分层或未映射时补一行说明。
    const cat = it.category
      ? (it.category.indexOf(" / ") >= 0 ? `<span style="color:#1a7f37">${esc(it.category)}</span>` : "")
      : `<span style="color:#a8720a">${tr("未映射")}</span>`;
    const kind = [it.type, it.gender].filter(Boolean).join(" · ");
    // 下拉里只放用户类别表里的类别名；空值 = 恢复按识别结果自动判。
    const opts = [`<option value="">${tr("自动判定")}</option>`].concat(
      cats.map((c) => {
        const label = c.name && c.name !== c.dir ? `${c.name}（${c.dir}）` : (c.dir || c.name);
        return `<option value="${esc(c.name || c.dir)}"${(c.name === it.base || c.dir === it.base) ? " selected" : ""}>${esc(label)}</option>`;
      })
    ).join("");
    return `<tr><td>${esc(it.name || it.key)}${it.manual ? ` <span class="muted" style="font-size:11px">${tr("手工")}</span>` : ""}</td>` +
      `<td>${esc(it.code || "?")} ${esc(it.area || "")}` +
      (kind ? `<div class="muted" style="font-size:11px">${esc(kind)}</div>` : "") +
      `</td><td>${cat}<div style="margin-top:3px;display:flex;gap:4px;align-items:center">` +
      `<select class="mini-cat" data-regioncat="${esc(it.key)}">${opts}</select>` +
      `<button class="mini" style="white-space:nowrap" data-regionset="${esc(it.key)}">${tr("归类")}</button></div></td>` +
      `<td><button class="mini" style="white-space:nowrap" data-regionforget="${esc(it.key)}">${tr("忘记")}</button></td></tr>`;
  }).join("");
  body.innerHTML = tr("需要你确认的艺人 {total} 位", { total: `<b>${total}</b>` }) +
    (unmapped ? tr("，其中 {n} 位没映射到分类", { n: `<b>${unmapped}</b>` }) : "") +
    (builtin ? tr("；内置清单 {n} 条已在后台匹配，不在此列", { n: `<b>${builtin}</b>` }) : "") +
    (items.length < total ? tr("（下列前 {n} 位）", { n: items.length }) : "") +
    `<table class="org-table" style="margin-top:6px"><thead><tr><th>${tr("艺人")}</th><th>${tr("国家 / 地区")}</th><th>${tr("会落到 / 手工改")}</th><th></th></tr></thead><tbody>${rows}</tbody></table>` +
    `<div class="muted" style="font-size:11.5px;margin-top:4px">${tr("这里只列库里识别到、需要人工确认的艺人。改完点「归类」固定到配置里的 regions.manual，下次识别不会覆盖；选「自动判定」再点归类 = 恢复自动。库里已分好目录的艺人不走这张表。")}</div>`;
}

/* 手工归类：把某位艺人固定到某个类别（清空 = 恢复自动）。 */
async function setRegionCategory(key, cat) {
  const body = $("#orgRegionBody");
  try {
    await api("/api/artist-regions/manual", {
      method: "POST",
      body: JSON.stringify({ artist: key, category: (cat || "").trim() }),
    });
    await loadRegions(true);
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("归类失败"))}</span>`;
  }
}

async function forgetRegion(key) {
  if (!key) return;
  try {
    await api("/api/artist-regions/forget", { method: "POST", body: JSON.stringify({ artist: key }) });
    await loadRegions(true);
  } catch (e) {
    const body = $("#orgRegionBody");
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("删除失败"))}</span>`;
  }
}

async function runRegionCheck() {
  const btn = $("#btnRegionCheck");
  const body = $("#orgRegionBody");
  if (btn) { btn.disabled = true; btn.textContent = tr("正在识别…"); }
  try {
    const r = await api("/api/artist-regions/check", { method: "POST", body: "{}" });
    if (body) body.innerHTML = tr("已开始识别。每个艺人约一秒，进度在右下角任务栏看。");
    if (r && r.job) {
      MLD.jobs.watchJob(r.job, false, () => { orgRegionsCache = null; loadRegions(true); });
    }
  } catch (e) {
    if (body) body.innerHTML = `<span style="color:#b03030">${esc(e.message || tr("启动失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("识别歌手地区"); }
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.regions。 */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, {
  loadOrgStyle, fillOrgStyles, applyOrgPreset, detectOrgStyle,
  parseCategoryLines, categoryLines,
  loadRegions, renderRegions, setRegionCategory, forgetRegion,
  runRegionCheck,
});
})(window.MLD = window.MLD || {});
