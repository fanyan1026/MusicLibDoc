/* 原生 ES module 构建产物（源：web-src/07c3-spectrum.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";

/*
 * 频谱弹窗：把 /api/track/spectrum 的曲线画到 canvas 上，并给出这次现算的判定。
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

/* 画一张频谱：x 轴 0..奈奎斯特，y 轴 -120..0 dB。
 * 参考线（16k/20k/22.05k）与截止虚线用不同颜色，避免和曲线混在一起。 */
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

  // 参考线：有损格式常见的截止位置
  [16000, 20000, 22050].forEach(hz => {
    if (hz >= nyq) return;
    ctx.strokeStyle = hz === 22050 ? "#4a5563" : "#39424e";
    ctx.setLineDash([4, 4]);
    ctx.beginPath(); ctx.moveTo(xOf(hz), padT); ctx.lineTo(xOf(hz), padT + plotH); ctx.stroke();
    ctx.setLineDash([]);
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
    ctx.fillText(label, Math.min(xOf(cut) + 4, W - 90), padT + 12);
  }

  // 奈奎斯特标注
  ctx.fillStyle = "#7b8794";
  ctx.fillText(trId("ui.spectrum.nyquist", "奈奎斯特 {khz}k", { khz: (nyq / 1000).toFixed(1) }),
    W - padR - 92, H - 8);
}

/* 打开某首歌的频谱弹窗。先画加载态，拿到数据后再补画。 */
export async function openSpectrum(id) {
  const t = S.tracks[id] || {};
  const request = showModal(
    trId("ui.spectrum.title", "频谱分析"),
    esc(t.name || ""),
    `<div id="specInfo" class="muted" style="margin-bottom:8px">${tr("加载中…")}</div>
     <canvas id="specCanvas" width="920" height="300" style="width:100%;height:auto;display:block;border-radius:8px"></canvas>
     <div id="specReasons" class="muted" style="margin-top:8px;font-size:12px"></div>`,
    `<button class="btn ghost" data-spec-nav="-1">${trId("ui.spectrum.prev", "上一段")}</button>
     <button class="btn ghost" data-spec-nav="1">${trId("ui.spectrum.next", "下一段")}</button>
     <button class="btn ghost" data-spec-close="1">${tr("关闭")}</button>`
  );
  let seg = -1;
  const load = async () => {
    const info = document.getElementById("specInfo");
    const canvas = document.getElementById("specCanvas");
    const reasons = document.getElementById("specReasons");
    if (!info || !canvas) return;
    try {
      const q = `/api/track/spectrum?track=${encodeURIComponent(id)}${seg >= 0 ? `&seg=${seg}` : ""}`;
      const data = await api(q);
      if (!isCurrentModalRequest(request)) return;
      seg = data.segment;
      const stored = data.stored || {};
      const lv = stored.level || data.level;
      info.innerHTML = `${trId("ui.spectrum.verdict", "判定：{level}", { level: esc(levelText(lv)) })} · ` +
        `${trId("ui.spectrum.rate", "采样率 {khz}k", { khz: (data.rate / 1000).toFixed(1) })} · ` +
        trId("ui.spectrum.segment", "第 {i}/{n} 段（{start}s 起）",
          { i: seg + 1, n: data.segments, start: Number(data.start_s).toFixed(0) }) +
        (data.cached ? ` · ${trId("ui.spectrum.cached", "缓存")}` : "");
      const rs = (stored.reasons || data.reasons || []);
      reasons.textContent = rs.length ? trId("ui.spectrum.basis", "依据：{list}", { list: rs.join("、") }) : "";
      drawSpectrum(canvas, data);
    } catch (e) {
      info.textContent = trId("ui.spectrum.load_failed", "读取频谱失败：{error}", { error: e.message });
    }
  };
  const foot = document.getElementById("modalFoot");
  if (foot) {
    foot.querySelectorAll("[data-spec-nav]").forEach(b => {
      b.addEventListener("click", async () => {
        seg = Math.max(0, (seg < 0 ? 1 : seg) + Number(b.getAttribute("data-spec-nav")));
        await load();
      });
    });
    const close = foot.querySelector("[data-spec-close]");
    if (close) close.addEventListener("click", () => hideModal());
  }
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
