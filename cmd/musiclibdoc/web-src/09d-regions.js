/*
 * @export regions: applyOrgPreset, detectOrgStyle, fillOrgStyles, loadOrgStyle
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr
 */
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

/* 命名风格预设与反推。 */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, {
  loadOrgStyle, fillOrgStyles, applyOrgPreset, detectOrgStyle,
});
})(window.MLD = window.MLD || {});
