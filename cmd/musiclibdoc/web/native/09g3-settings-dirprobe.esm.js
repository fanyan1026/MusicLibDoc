/* 原生 ES module 构建产物（源：web-src/09g3-settings-dirprobe.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09g-settings-panels.esm.js";

/*
 * @export settings: dirProbeFailLine, dirProbeFailText, dirProbeFailedBlock, loadDirProbe, refreshDirProbe, scheduleDirProbe, stopDirProbeTimer
 * @import core: API_BASE, api, esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import settings: cacheSectionVisible
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, api, toast, API_BASE } from "./01-core.esm.js";
const { tr } = MLD.i18n;import { cacheSectionVisible } from "./09g-settings-panels.esm.js";

/* 目录访问体检：默认不探测。只有用户主动点「全库体检」才遍历整库（会唤醒磁盘），
   后台执行、显示进度、可取消。没体检过时明确显示「未体检」，不默认打绿勾。 */
let dirProbeTimer = null;
// 体检进行中每 3 秒轮询一次；只能有一个定时器，且抽屉关闭 / 切离乐库页时停止，
// 否则网络盘卡住时页面会一直后台请求。
export function scheduleDirProbe(ms) {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  if (!MLD.shared.drawerOpen || !cacheSectionVisible()) return;
  dirProbeTimer = setTimeout(loadDirProbe, ms);
}
export function stopDirProbeTimer() {
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
}
// 单个音乐根内联渲染的失败目录上限；其余折叠进 <details>，
// 整库只读几千个目录时避免一次生成几千个 DOM 节点。
const DIR_PROBE_FAIL_PREVIEW = 30;

export function dirProbeFailLine(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return `<div style="margin-left:14px;font-size:11.5px;color:var(--red)">✕ ${esc(dir)}${why ? " — " + esc(why) : ""}</div>`;
}

export function dirProbeFailText(f) {
  const dir = typeof f === "string" ? f : ((f && f.dir) || "");
  const why = (f && f.reason) || "";
  return dir + (why ? " — " + why : "");
}

export function dirProbeFailedBlock(p) {
  const list = p.failed || [];
  if (!list.length) return "";
  const total = Number(p.failed_total) || list.length;
  const head = list.slice(0, DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailLine).join("");
  let block = head;
  if (list.length > DIR_PROBE_FAIL_PREVIEW) {
    const rest = list.slice(DIR_PROBE_FAIL_PREVIEW).map(dirProbeFailText).join("\n");
    block += `<details style="margin-left:14px;margin-top:4px">
      <summary style="font-size:11.5px;color:var(--red)">${tr("其余 {n} 个失败目录（点击展开）", { n: list.length - DIR_PROBE_FAIL_PREVIEW })}</summary>
      <pre style="white-space:pre-wrap;word-break:break-all;font-size:11.5px;margin:4px 0 0">${esc(rest)}</pre>
    </details>`;
  }
  // 接口每个根最多回传 200 条；被截断时给完整清单下载入口。
  if (p.failed_truncated || total > list.length) {
    block += `<div style="margin-left:14px;font-size:11.5px" class="muted">${tr("共 {total} 个失败目录，页面仅展示前 {shown} 个；", { total, shown: list.length })}<a href="${API_BASE}/api/dirprobe/failed" download>${tr("下载完整清单")}</a></div>`;
  }
  return block;
}

export async function loadDirProbe() {
  const body = $("#dirProbeBody");
  if (!body) return;
  let r;
  try { r = await api("/api/dirprobe?consume_warnings=1"); }
  catch (e) {
    body.innerHTML = `<span style="color:var(--red)">${tr("读取体检结果失败：{error}", { error: esc(e.message || e) })}</span>`;
    // 体检可能还在跑：保留错误提示，但稍后继续拉，避免进度永久冻结。
    if (MLD.shared.drawerOpen && cacheSectionVisible()) scheduleDirProbe(3000);
    return;
  }
  if (dirProbeTimer) { clearTimeout(dirProbeTimer); dirProbeTimer = null; }
  const btn = $("#btnDirProbeRefresh");
  if (btn) btn.textContent = r.running ? tr("取消体检") : tr("全库体检");
  // 保存配置时权限检查超时、之后才返回的失败提示：只在这一次拉取时展示。
  const lateWarns = (r.warnings || [])
    .map(w => `<div style="font-size:11.5px;color:var(--red)">✕ ${esc(w)}</div>`).join("");
  if (r.running) {
    body.innerHTML = lateWarns + `<div class="hint" style="font-size:12px;color:var(--accent,#4a90d9)">${tr("⏳ 正在全库体检：已检查 {n} 个目录…（本页会自动刷新；点「取消体检」可中止）", { n: Number(r.checked || 0) })}</div>`;
    scheduleDirProbe(3000);
    return;
  }
  if (!r.probed) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未体检。点「全库体检」会遍历所有音乐目录并唤醒磁盘，只在排查权限问题时使用。")}</span>`;
    return;
  }
  const list = r.results || [];
  if (!list.length) {
    body.innerHTML = lateWarns + `<span class="muted">${tr("未配置音乐目录，填好保存后再做体检。")}</span>`;
    return;
  }
  const rows = list.map(p => {
    const rw = !p.readable
      ? `${tr("读")} <span style="color:var(--red)">✕</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`
      : p.writable
        ? `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--green)">✓</span>`
        : `${tr("读")} <span style="color:var(--green)">✓</span> / ${tr("写")} <span style="color:var(--red)">✕</span>`;
    const fails = dirProbeFailedBlock(p);
    return `<div style="padding:6px 0;border-bottom:1px dashed rgba(127,127,127,.25)">
      <div style="font-size:12.5px"><b style="word-break:break-all">${esc(p.dir)}</b> — ${rw}<br>
      <span class="muted" style="font-size:11.5px">${tr("已检查 {n} 个目录（子目录 {sub} 个）", { n: Number(p.checked || 0), sub: Number(p.sub_total || 0) })}</span></div>${fails}</div>`;
  }).join("");
  body.innerHTML = lateWarns + rows
    + `<div class="hint" style="margin-top:8px;font-size:11.5px">${tr("体检时间 {at}。「可写」= 目录能建/删新文件；已有音频文件本身的写权限另见曲目的「标签可写」状态。", { at: esc(r.at) })}</div>`;
}

export async function refreshDirProbe(btn) {
  // 先取状态：正在跑时这个按钮是「取消体检」，不重复触发。
  let state = null;
  try { state = await api("/api/dirprobe"); } catch (e) { /* 状态读不到就直接尝试启动 */ }
  if (state && state.running) {
    if (!confirm(tr("正在体检中，确定取消这一轮吗？取消后保留上一次的体检结果。"))) return;
    btn.disabled = true;
    try { await api("/api/dirprobe/cancel", { method: "POST" }); toast(tr("已请求取消体检")); }
    catch (e) { toast(tr("取消失败：{error}", { error: e.message }), "err"); }
    btn.disabled = false;
    scheduleDirProbe(800);
    return;
  }
  if (!confirm(tr("全库体检会遍历所有音乐目录并唤醒磁盘，目录很多时可能持续较久。确定开始？"))) return;
  btn.disabled = true;
  try {
    const r = await api("/api/dirprobe/refresh", { method: "POST" });
    if (r && r.already_running) toast(tr("已有一轮体检在进行中，无需重复触发"));
  } catch (e) { toast(tr("触发体检失败：{error}", { error: e.message }), "err"); }
  btn.disabled = false;
  scheduleDirProbe(800);
}

/* 目录访问体检：轮询、失败清单与全库体检入口。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { dirProbeFailLine, dirProbeFailText, dirProbeFailedBlock, loadDirProbe, refreshDirProbe, scheduleDirProbe, stopDirProbeTimer });
