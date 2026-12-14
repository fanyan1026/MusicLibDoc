/* 原生 ES module 构建产物（源：web-src/09a3-services-net.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";

/*
 * @export services: lookupArtistAliases, renderNet, runNetprobe
 * @import actions: runQueryJob
 * @import core: api, esc
 * @import dom: $
 * @import i18n: apiErrTexts, tr, trApiItem
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { apiErrTexts, tr, trApiItem } = MLD.i18n;import { $, api, esc } from "./01-core.esm.js";
import { runQueryJob } from "./06a-actions-core.esm.js";

/* 网络诊断：DNS / TCP / TLS / HTTP 分层结果 */
export function renderNet(d) {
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

export async function runNetprobe() {
  const box = $("#netResult");
  if (box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在分层探测各域名（最多约 20 秒）…")}</span>`;
  try {
    const d = await api("/api/netprobe");
    renderNet(d);
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("诊断失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

export async function lookupArtistAliases() {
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

/* 网络诊断与歌手别名联网查询。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { lookupArtistAliases, renderNet, runNetprobe });
