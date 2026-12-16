/* 原生 ES module 构建产物（源：web-src/07c3-spectrum.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";

/*
 * 频谱弹窗：打开时算一次「全曲谱面」（/api/track/fullspectrum），
 * 同时得到全曲平均曲线与全曲时频谱，两个页签共用这一份数据。
 * 页签切换只重画，不重算；数据只活在这个弹窗里，关掉即丢，不写库、不跨次缓存。
 * 判定仍来自扫描时三段抽样入库的结论，这里只负责让人自己看形态。
 * 检测本身是后台任务（这里只负责启动按钮）。
 * @export detail: openSpectrum
 * @export main: startLosslessScan
 * @import actions: startJob
 * @import cmd: on, run
 * @import core: api, esc
 * @import i18n: tr, trId
 * @import ui: hideModal, isCurrentModalRequest, showModal
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trId } = MLD.i18n;import { api, esc } from "./01-core.esm.js";
import { startJob } from "./06a-actions-core.esm.js";
import { hideModal, isCurrentModalRequest, showModal } from "./07-modal.esm.js";

const S = MLD.state;

function levelText(lv) {
  switch (lv) {
    case "ok": return trId("ui.spectrum.level.ok", "无损");
    case "suspect": return trId("ui.spectrum.level.suspect", "可疑");
    case "upsampled": return trId("ui.spectrum.level.upsampled", "升频");
    case "fake": return trId("ui.spectrum.level.fake", "有损");
    case "unknown": return trId("ui.spectrum.level.unknown", "未判定");
    default: return lv || "";
  }
}

/* 后端落库的是原因码（hf_cliff / album_mixed_source …），直接显示就是英文码。
 * 逐码译成中文；未知码原样显示，避免以后新增码在前端变成空白。 */
function reasonText(code) {
  switch (code) {
    case "hf_cliff": return trId("ui.reason.hf_cliff", "高频断崖");
    case "hf_cliff_single": return trId("ui.reason.hf_cliff_single", "单段断崖（证据不足）");
    case "upsample_step_22k": return trId("ui.reason.step_22k", "升频（内容止于 22.05k）");
    case "upsample_step_hint": return trId("ui.reason.step_hint", "疑似升频（截止贴近 22.05k）");
    case "upsample_step_24k": return trId("ui.reason.step_24k", "升频（内容止于 24k）");
    case "upsample_step_16k": return trId("ui.reason.step_16k", "升频（内容止于 16k）");
    case "hf_attenuated": return trId("ui.reason.hf_attenuated", "高频整体缩水");
    case "hf_attenuated_strong": return trId("ui.reason.hf_attenuated_strong", "高频基本消失");
    case "bit_depth_padded": return trId("ui.reason.bit_depth_padded", "位深注水");
    case "lossy_container": return trId("ui.reason.lossy_container", "容器本身即有损编码");
    case "too_short": return trId("ui.reason.too_short", "时长过短，无法判定");
    case "no_signal": return trId("ui.reason.no_signal", "没有可用信号");
    case "bad_rate": return trId("ui.reason.bad_rate", "采样率异常");
    case "album_mixed_source": return trId("ui.reason.album_mixed_source", "同专辑存在确定有损曲目");
    default: return code;
  }
}

/* 启动全库检测。force=true 表示忽略已有结论全部重算（换过判据阈值后要用它）。 */
export function startLosslessScan(force) {
  const desc = force
    ? trId("ui.lossless.recheck", "重新检测真假无损")
    : trId("ui.lossless.start", "真假无损检测");
  return startJob(
    api("/api/lossless", { method: "POST", body: JSON.stringify({ force: !!force }) }),
    desc,
    () => MLD.cmd.run("settings.refreshData")
  );
}

/* 两条固定参考线：16k 是 128k MP3 的常见截止，21.5k 是判据里的有损上限
 * （高频内容止于其下即判有损，对应 rules.go 的 fakeUpperHz）。
 * 位置与曲目无关，先认线再看谱面，就能把「到线为止」和「自然滚降」分开。 */
const SPEC_REFS = [
  { hz: 16000, color: "#7d8b99", label: () => trId("ui.spectrum.ref.128k", "128k 截止") },
  { hz: 21500, color: "#c08a3e", label: () => trId("ui.spectrum.ref.limit", "有损上限 21.5k") },
];

/* 画一张频谱曲线：x 轴 0..奈奎斯特，y 轴 -120..0 dB。
 * 参考线（16k/21.5k）与截止虚线用不同颜色，避免和曲线混在一起。 */
function drawSpectrum(canvas, data) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const W = canvas.width, H = canvas.height;
  const padL = 46, padR = 12, padT = 16, padB = 26;
  const plotW = W - padL - padR, plotH = H - padT - padB;
  ctx.clearRect(0, 0, W, H);
  ctx.fillStyle = "#0b0f14";
  ctx.fillRect(0, 0, W, H);

  const nyq = Number(data.nyquist_hz) || 22050;
  const xOf = hz => padL + (hz / nyq) * plotW;
  // dB 映射：0dB 在顶部，-120dB 在底部。
  const yDb = v => padT + (1 - (Math.max(-120, Math.min(0, v)) + 120) / 120) * plotH;

  // 网格与刻度
  ctx.strokeStyle = "#1f2a37";
  ctx.lineWidth = 1;
  ctx.font = "11px system-ui, sans-serif";
  ctx.fillStyle = "#7b8794";
  for (let db = 0; db >= -120; db -= 20) {
    const y = yDb(db);
    ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
    ctx.fillText(db + " dB", 6, y + 4);
  }
  // 右侧底部留给「奈奎斯特」标注，刻度只画到距奈奎斯特 3kHz 以内。
  for (let khz = 5; khz * 1000 <= nyq - 3000; khz += 5) {
    const x = xOf(khz * 1000);
    ctx.beginPath(); ctx.moveTo(x, padT); ctx.lineTo(x, padT + plotH); ctx.stroke();
    ctx.fillText(khz + "k", x - 8, H - 8);
  }

  // 固定参考线：位置不随曲目变化，标出「128k 截止」与「有损上限」。
  ctx.font = "10px system-ui, sans-serif";
  SPEC_REFS.forEach((ref, i) => {
    if (ref.hz >= nyq) return;
    const x = xOf(ref.hz);
    ctx.strokeStyle = ref.color;
    ctx.setLineDash([5, 4]);
    ctx.beginPath(); ctx.moveTo(x, padT); ctx.lineTo(x, padT + plotH); ctx.stroke();
    ctx.setLineDash([]);
    ctx.fillStyle = ref.color;
    // 两条线的文字错开一行，并留出右边界宽度，避免最后一个字被裁掉。
    const text = ref.label(), tw = ctx.measureText(text).width;
    ctx.fillText(text, Math.min(x + 3, W - padR - tw - 2), padT + 10 + i * 13);
  });

  // 曲线
  const freqs = data.freqs || [], db = data.db || [];
  if (freqs.length && db.length) {
    ctx.strokeStyle = "#5ac8fa";
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    for (let i = 0; i < freqs.length && i < db.length; i++) {
      const x = xOf(freqs[i]), y = yDb(db[i]);
      if (i === 0) ctx.moveTo(x, y); else ctx.lineTo(x, y);
    }
    ctx.stroke();
  }

  // 截止线
  const cut = Number(data.cutoff_hz);
  if (cut && cut > 0 && cut < nyq) {
    ctx.strokeStyle = "#ff5f56";
    ctx.lineWidth = 1.5;
    ctx.beginPath(); ctx.moveTo(xOf(cut), padT); ctx.lineTo(xOf(cut), padT + plotH); ctx.stroke();
    ctx.fillStyle = "#ff5f56";
    const label = trId("ui.spectrum.cutoff", "截止 {khz}k", { khz: (cut / 1000).toFixed(1) });
    // 截止位置常常就压在 21.5k 那条参考线上，文字往下让一行，两者都读得出来。
    const lw = ctx.measureText(label).width;
    ctx.fillText(label, Math.min(xOf(cut) + 4, W - padR - lw - 2), padT + 36);
  }

  // 奈奎斯特标注
  ctx.fillStyle = "#7b8794";
  ctx.fillText(trId("ui.spectrum.nyquist", "奈奎斯特 {khz}k", { khz: (nyq / 1000).toFixed(1) }),
    W - padR - 92, H - 8);
}

/* Spek 风格配色：0（-120dB）纯黑，靠下是蓝紫，中段绿黄，0dB 红。
 * stops 是 0..1 上的锚点，色值之间线性插值，比 HSL 旋转更接近原图。 */
const WF_STOPS = [
  [0.00, [0, 0, 0]], [0.14, [12, 8, 52]], [0.30, [22, 58, 138]],
  [0.45, [26, 138, 158]], [0.60, [46, 176, 92]], [0.75, [210, 200, 62]],
  [0.88, [232, 128, 44]], [1.00, [250, 42, 40]],
];

function wfColor(v) {
  const t = Math.max(0, Math.min(255, v)) / 255;
  for (let i = 1; i < WF_STOPS.length; i++) {
    const [p1, c1] = WF_STOPS[i];
    if (t <= p1) {
      const [p0, c0] = WF_STOPS[i - 1];
      const k = (t - p0) / (p1 - p0 || 1);
      return [c0[0] + (c1[0] - c0[0]) * k, c0[1] + (c1[1] - c0[1]) * k, c0[2] + (c1[2] - c0[2]) * k];
    }
  }
  return WF_STOPS[WF_STOPS.length - 1][1];
}

/* 把 base64 的 w×h 字节画成一张小 canvas（行 0 是 0Hz，画的时候翻到下面）。 */
function wfBitmap(data) {
  const w = Number(data.width) || 0, h = Number(data.height) || 0;
  const raw = atob(String(data.data || ""));
  if (!w || !h || raw.length < w * h) return null;
  const off = document.createElement("canvas");
  off.width = w; off.height = h;
  const ctx = off.getContext("2d");
  if (!ctx) return null;
  const img = ctx.createImageData(w, h);
  for (let y = 0; y < h; y++) {
    const src = (h - 1 - y) * w;
    for (let x = 0; x < w; x++) {
      const c = wfColor(raw.charCodeAt(src + x));
      const o = (y * w + x) * 4;
      img.data[o] = c[0]; img.data[o + 1] = c[1]; img.data[o + 2] = c[2]; img.data[o + 3] = 255;
    }
  }
  ctx.putImageData(img, 0, 0);
  return off;
}

/* 时频谱的坐标轴：左侧频率（每 5k），顶部单独一行标奈奎斯特（否则顶边没有刻度，
 * 分不清「内容只到 21k」和「只是画到顶」），底部时间 5 等分。 */
function wfAxes(ctx, box, nyq, seconds, cut) {
  const { W, H, padL, padR, padT, plotW, plotH } = box;
  ctx.strokeStyle = "#2a3644";
  ctx.lineWidth = 1;
  ctx.font = "11px system-ui, sans-serif";
  ctx.fillStyle = "#8b97a4";
  for (let khz = 0; khz * 1000 <= nyq; khz += 5) {
    const y = padT + (1 - (khz * 1000) / nyq) * plotH;
    if (y < padT - 1) break;
    ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
    ctx.fillText(khz + "k", 6, y + 4);
  }
  // 顶边（奈奎斯特）单独标注：每 5k 的刻度到 20k 就结束，顶边必须有自己的一行。
  ctx.strokeStyle = "#3d4b5c";
  ctx.beginPath(); ctx.moveTo(padL, padT); ctx.lineTo(W - padR, padT); ctx.stroke();
  ctx.fillStyle = "#9aa6b2";
  const nyqText = trId("ui.spectrum.nyq_top", "{khz}k 奈奎斯特", { khz: (nyq / 1000).toFixed(1) });
  ctx.fillText(nyqText, W - padR - ctx.measureText(nyqText).width, padT - 6);

  // 固定参考线：横向两条，位置与曲目无关。文字贴左内侧并垫一层底色，
  // 右侧留给「本次截止」的红字，否则两条高频标注会挤在同一个角上。
  ctx.font = "10px system-ui, sans-serif";
  SPEC_REFS.forEach(ref => {
    if (ref.hz >= nyq) return;
    const y = padT + (1 - ref.hz / nyq) * plotH;
    ctx.strokeStyle = ref.color;
    ctx.setLineDash([5, 4]);
    ctx.beginPath(); ctx.moveTo(padL, y); ctx.lineTo(W - padR, y); ctx.stroke();
    ctx.setLineDash([]);
    const text = ref.label();
    const tw = ctx.measureText(text).width;
    // 21.5k 这条离顶边只有几像素，文字压在图上会糊；贴边时改画在线下方。
    const ty = y < padT + 18 ? y + 12 : y - 4;
    ctx.fillStyle = "rgba(11,15,20,0.72)";
    ctx.fillRect(padL + 3, ty - 9, tw + 6, 12);
    ctx.fillStyle = ref.color;
    ctx.fillText(text, padL + 6, ty);
  });

  // 判定给出的截止位置：红色虚线，和上面两条灰色线一起看就知道差在哪。
  const cutHz = Number(cut) || 0;
  if (cutHz > 0 && cutHz < nyq) {
    const x = padL + (cutHz / nyq) * plotW;
    ctx.strokeStyle = "#ff5f56";
    ctx.setLineDash([4, 4]);
    ctx.beginPath(); ctx.moveTo(x, padT); ctx.lineTo(x, padT + plotH); ctx.stroke();
    ctx.setLineDash([]);
    ctx.fillStyle = "#ff5f56";
    const cutText = trId("ui.spectrum.cutoff", "截止 {khz}k", { khz: (cutHz / 1000).toFixed(1) });
    ctx.fillText(cutText, Math.min(x + 3, W - padR - ctx.measureText(cutText).width), padT + 24);
  }

  const total = Math.max(1, Number(seconds) || 1);
  for (let i = 0; i <= 5; i++) {
    const x = padL + (i / 5) * plotW;
    const s = Math.round((i / 5) * total);
    ctx.beginPath(); ctx.moveTo(x, padT); ctx.lineTo(x, padT + plotH); ctx.stroke();
    ctx.fillText(`${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`, Math.min(x + 3, W - 30), H - 8);
  }
}

/* 画时频谱：底图按 plot 区域缩放贴上去，再盖一层坐标轴。
 * 顶部留出 10px 给奈奎斯特那一行，底边留 28px 给时间刻度。 */
function drawWaterfall(canvas, data) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const W = canvas.width, H = canvas.height;
  const box = { W, H, padL: 46, padR: 12, padT: 22, padB: 28 };
  const { padL, padT } = box;
  const plotW = W - box.padL - box.padR, plotH = H - box.padT - box.padB;
  ctx.clearRect(0, 0, W, H);
  ctx.fillStyle = "#0b0f14";
  ctx.fillRect(0, 0, W, H);

  const bmp = wfBitmap(data);
  if (bmp) {
    ctx.imageSmoothingEnabled = true;
    ctx.drawImage(bmp, padL, padT, plotW, plotH);
  }
  wfAxes(ctx, { ...box, plotW, plotH }, Number(data.nyquist_hz) || 22050, data.seconds, data.cutoff_hz);
}

/* 打开某首歌的频谱弹窗：先算全曲谱面（一次），再按页签渲染。
 * 默认落在时频谱（整首形态最适合肉眼判断），曲线上保留全曲平均谱。 */
export async function openSpectrum(id) {
  const t = S.tracks[id] || {};
  const request = showModal(
    trId("ui.spectrum.title", "频谱分析"),
    esc(t.name || ""),
    `<div class="specTabs" style="display:flex;gap:8px;margin-bottom:10px">
       <button class="btn ghost" data-spec-tab="wf">${trId("ui.spectrum.tab.waterfall", "时频谱")}</button>
       <button class="btn ghost" data-spec-tab="curve">${trId("ui.spectrum.tab.curve", "曲线")}</button>
     </div>
     <div id="specInfo" class="muted" style="margin-bottom:8px">${trId("ui.spectrum.wf_loading", "计算全曲谱面…（整首逐帧分析，约 1–5 秒）")}</div>
     <canvas id="specCanvas" width="920" height="320" style="width:100%;height:auto;display:block;border-radius:8px"></canvas>
     <div id="specLegend" class="muted" style="margin-top:6px;font-size:12px"></div>
     <div id="specReasons" class="muted" style="margin-top:8px;font-size:12px"></div>`,
    `<button class="btn ghost" data-spec-close="1">${tr("关闭")}</button>`
  );
  let tab = "wf", full = null;
  const p = () => ({
    info: document.getElementById("specInfo"),
    canvas: document.getElementById("specCanvas"),
    legend: document.getElementById("specLegend"),
    reasons: document.getElementById("specReasons"),
  });

  const head = data => {
    const st = data.stored || {};
    const parts = [];
    if (data.stored_level) {
      parts.push(trId("ui.spectrum.verdict", "判定：{level}", { level: esc(levelText(data.stored_level)) }));
    }
    parts.push(trId("ui.spectrum.rate", "采样率 {khz}k", { khz: (data.rate / 1000).toFixed(1) }));
    // 声道与容器参数：判据是逐声道做的，结论出自哪一条声道、容器原本几个声道，
    // 决定这份结论的适用范围（6 声道下混成两路时，反相相消会造出假的断崖）。
    if (st.channel) parts.push(trId("ui.spectrum.channel", "声道 {ch}", { ch: esc(st.channel) }));
    if (Number(st.channels) > 2) {
      parts.push(trId("ui.spectrum.downmix", "容器 {c} 声道，已下混两路分析", { c: Number(st.channels) }));
    } else if (st.channels && st.bits) {
      parts.push(trId("ui.spectrum.container", "容器 {c} 声道 / {b}bit", { c: Number(st.channels), b: Number(st.bits) }));
    }
    return parts.join(" · ") + " · ";
  };

  const render = () => {
    const el = p();
    if (!el.info || !el.canvas || !full) return;
    const secs = Math.round(Number(full.seconds) || 0);
    if (tab === "wf") {
      el.info.innerHTML = head(full) + trId("ui.spectrum.wf_info",
        "时频谱 · 全曲 {s}s · 帧长 {frame} · 越亮能量越高", { s: secs, frame: full.frame });
      drawWaterfall(el.canvas, full);
    } else {
      el.info.innerHTML = head(full) + trId("ui.spectrum.curve_info",
        "曲线 · 全曲 {s}s 平均谱 · 512 点", { s: secs });
      drawSpectrum(el.canvas, full);
    }
    const rs = ((full.stored || {}).reasons || []);
    el.reasons.textContent = rs.length
      ? trId("ui.spectrum.basis", "依据：{list}", { list: rs.map(reasonText).join("、") })
      : "";
    if (el.legend) el.legend.textContent = trId("ui.spectrum.ref_legend",
      "虚线：16k 是 128k MP3 常见截止，21.5k 是有损判定上限（高频止于其下即判有损）；顶边实线是奈奎斯特，红虚线是本次给出的截止位置。");
  };

  const load = async () => {
    try {
      const data = await api(`/api/track/fullspectrum?track=${encodeURIComponent(id)}`);
      if (!isCurrentModalRequest(request)) return;
      full = data;
      render();
    } catch (e) {
      const el = p();
      if (el.info) el.info.textContent = trId("ui.spectrum.load_failed", "读取频谱失败：{error}", { error: e.message });
    }
  };

  const syncTabs = () => {
    document.querySelectorAll("[data-spec-tab]").forEach(b => {
      const on = b.getAttribute("data-spec-tab") === tab;
      b.classList.toggle("primary", on);
      b.classList.toggle("ghost", !on);
    });
  };
  const body = document.getElementById("modalBody");
  if (body) body.querySelectorAll("[data-spec-tab]").forEach(b => {
    b.addEventListener("click", () => {
      const want = b.getAttribute("data-spec-tab");
      if (want === tab) return;
      tab = want;
      syncTabs();
      render();
    });
  });
  const close = document.getElementById("modalFoot")?.querySelector("[data-spec-close]");
  if (close) close.addEventListener("click", () => hideModal());
  syncTabs();
  await load();
}

/* 把入口登记成命令：02b/05a0 的按钮分发在更早的段里，不能反向 import 本段。 */
MLD.cmd.on("detail.openSpectrum", openSpectrum);
MLD.cmd.on("main.startLosslessScan", startLosslessScan);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
MLD.main = MLD.main || {};
Object.assign(MLD.detail, { openSpectrum });
Object.assign(MLD.main, { startLosslessScan });
