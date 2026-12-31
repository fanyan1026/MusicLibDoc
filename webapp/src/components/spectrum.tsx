/**
 * 频谱图：判定原因文案、曲线/时频绘制、SpectrumModal。
 *
 * 两块画布共用一次「全曲谱面」请求：时频谱看整首形态，曲线看全曲平均谱。
 */
import { useEffect, useRef, useState } from "react";
import { get } from "../api/client";
import type { Spectrum } from "../api/types";
import { t, trText, type MessageKey } from "../i18n";
import { Modal } from "./overlay";

const SPECTRUM_REASON_KEYS: Record<string, MessageKey> = {
  hf_cliff: "ui.reason.hf_cliff",
  hf_cliff_single: "ui.reason.hf_cliff_single",
  step_22k: "ui.reason.step_22k",
  step_hint: "ui.reason.step_hint",
  step_24k: "ui.reason.step_24k",
  step_16k: "ui.reason.step_16k",
  hf_attenuated: "ui.reason.hf_attenuated",
  hf_attenuated_strong: "ui.reason.hf_attenuated_strong",
  bit_depth_padded: "ui.reason.bit_depth_padded",
  lossy_container: "ui.reason.lossy_container",
  too_short: "ui.reason.too_short",
  no_signal: "ui.reason.no_signal",
  bad_rate: "ui.reason.bad_rate",
  album_mixed_source: "ui.reason.album_mixed_source",
};

function spectrumReasonLabel(r: unknown): string {
  const code = String(r || "");
  const key = SPECTRUM_REASON_KEYS[code];
  return key ? t(key) : trText(code);
}

/** 频谱图：两个页签共用一次「全曲谱面」请求——时频谱看整首形态，曲线看全曲平均谱。 */
const LEVEL_KEY: Record<string, MessageKey> = {
  ok: "ui.common.lossless",
  suspect: "ui.lossless.suspect",
  fake: "ui.common.fake_lossless",
  unknown: "ui.lossless.unchecked",
};

function levelText(d: Spectrum): string {
  const lv = d.level || d.stored_level || "";
  const key = LEVEL_KEY[lv];
  return key ? t(key) : lv;
}

/** 两条固定参考线：16k 是 128k MP3 的常见截止，21.5k 是判据里的有损上限。 */
const SPEC_REFS: { hz: number; color: string; labelKey: MessageKey }[] = [
  { hz: 16000, color: "#7d8b99", labelKey: "ui.spectrum.ref_128k_cutoff" },
  { hz: 21500, color: "#c08a3e", labelKey: "ui.spectrum.ref_lossy_ceiling" },
];

/** 曲线：x 轴 0..奈奎斯特，y 轴 -120..0 dB，参考线与截止虚线单独上色。 */
function drawCurve(canvas: HTMLCanvasElement, d: Spectrum) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const W = canvas.width;
  const H = canvas.height;
  const padL = 52;
  const padR = 14;
  const padT = 18;
  const padB = 28;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;
  ctx.clearRect(0, 0, W, H);
  ctx.fillStyle = "#0b0f14";
  ctx.fillRect(0, 0, W, H);

  const nyq = Number(d.nyquist_hz) || 22050;
  const xOf = (hz: number) => padL + (hz / nyq) * plotW;
  const yDb = (v: number) => padT + (1 - (Math.max(-120, Math.min(0, v)) + 120) / 120) * plotH;

  ctx.strokeStyle = "#1f2a37";
  ctx.lineWidth = 1;
  ctx.font = "11px system-ui, sans-serif";
  for (let db = 0; db >= -120; db -= 20) {
    const y = yDb(db);
    ctx.beginPath();
    ctx.moveTo(padL, y);
    ctx.lineTo(W - padR, y);
    ctx.stroke();
    ctx.fillStyle = "#7b8794";
    ctx.fillText(`${db} dB`, 6, y + 4);
  }
  for (let khz = 5; khz * 1000 <= nyq - 3000; khz += 5) {
    const x = xOf(khz * 1000);
    ctx.beginPath();
    ctx.moveTo(x, padT);
    ctx.lineTo(x, padT + plotH);
    ctx.stroke();
    ctx.fillStyle = "#7b8794";
    ctx.fillText(`${khz}k`, x - 8, H - 8);
  }

  ctx.font = "10px system-ui, sans-serif";
  SPEC_REFS.forEach((ref, i) => {
    if (ref.hz >= nyq) return;
    const x = xOf(ref.hz);
    ctx.strokeStyle = ref.color;
    ctx.setLineDash([5, 4]);
    ctx.beginPath();
    ctx.moveTo(x, padT);
    ctx.lineTo(x, padT + plotH);
    ctx.stroke();
    ctx.setLineDash([]);
    const label = t(ref.labelKey);
    const tw = ctx.measureText(label).width;
    ctx.fillStyle = ref.color;
    ctx.fillText(label, Math.min(x + 3, W - padR - tw - 2), padT + 10 + i * 13);
  });

  const freqs = d.freqs || [];
  const dbs = d.db || [];
  if (freqs.length && dbs.length) {
    ctx.strokeStyle = "#5ac8fa";
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    for (let i = 0; i < freqs.length && i < dbs.length; i++) {
      const x = xOf(freqs[i]);
      const y = yDb(dbs[i]);
      if (i === 0) ctx.moveTo(x, y);
      else ctx.lineTo(x, y);
    }
    ctx.stroke();
  }

  const cut = Number(d.cutoff_hz);
  if (cut > 0 && cut < nyq) {
    ctx.strokeStyle = "#ff5f56";
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    ctx.moveTo(xOf(cut), padT);
    ctx.lineTo(xOf(cut), padT + plotH);
    ctx.stroke();
    const label = t("ui.spectrum.cutoff_k", { freq: (cut / 1000).toFixed(1) });
    const lw = ctx.measureText(label).width;
    ctx.fillStyle = "#ff5f56";
    ctx.fillText(label, Math.min(xOf(cut) + 4, W - padR - lw - 2), padT + 36);
  }

  ctx.fillStyle = "#7b8794";
  const nyqText = t("ui.spectrum.nyquist_k", { freq: (nyq / 1000).toFixed(1) });
  ctx.fillText(nyqText, W - padR - ctx.measureText(nyqText).width, H - 8);
}

/** Spek 风格配色：0（-120dB）纯黑，靠下蓝紫，中段绿黄，0dB 红。 */
const WF_STOPS: Array<[number, [number, number, number]]> = [
  [0.0, [0, 0, 0]],
  [0.14, [12, 8, 52]],
  [0.3, [22, 58, 138]],
  [0.45, [26, 138, 158]],
  [0.6, [46, 176, 92]],
  [0.75, [210, 200, 62]],
  [0.88, [232, 128, 44]],
  [1.0, [250, 42, 40]],
];

function wfColor(v: number): [number, number, number] {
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

/** base64 的 w×h 字节 → 小 canvas（行 0 是 0Hz，画的时候翻到下面）。 */
function wfBitmap(d: Spectrum): HTMLCanvasElement | null {
  const w = Number(d.width) || 0;
  const h = Number(d.height) || 0;
  let raw = "";
  try {
    raw = atob(String(d.data || ""));
  } catch {
    return null;
  }
  if (!w || !h || raw.length < w * h) return null;
  const off = document.createElement("canvas");
  off.width = w;
  off.height = h;
  const ctx = off.getContext("2d");
  if (!ctx) return null;
  const img = ctx.createImageData(w, h);
  for (let y = 0; y < h; y++) {
    const src = (h - 1 - y) * w;
    for (let x = 0; x < w; x++) {
      const c = wfColor(raw.charCodeAt(src + x));
      const o = (y * w + x) * 4;
      img.data[o] = c[0];
      img.data[o + 1] = c[1];
      img.data[o + 2] = c[2];
      img.data[o + 3] = 255;
    }
  }
  ctx.putImageData(img, 0, 0);
  return off;
}

/** 时频谱：底图缩放到绘图区，再盖一层频率/时间坐标轴与参考线。 */
function drawWaterfall(canvas: HTMLCanvasElement, d: Spectrum) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const W = canvas.width;
  const H = canvas.height;
  const padL = 52;
  const padR = 14;
  const padT = 24;
  const padB = 30;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;
  ctx.clearRect(0, 0, W, H);
  ctx.fillStyle = "#0b0f14";
  ctx.fillRect(0, 0, W, H);

  const bmp = wfBitmap(d);
  if (bmp) {
    ctx.imageSmoothingEnabled = true;
    ctx.drawImage(bmp, padL, padT, plotW, plotH);
  }

  const nyq = Number(d.nyquist_hz) || 22050;
  ctx.strokeStyle = "#2a3644";
  ctx.lineWidth = 1;
  ctx.font = "11px system-ui, sans-serif";
  for (let khz = 0; khz * 1000 <= nyq; khz += 5) {
    const y = padT + (1 - (khz * 1000) / nyq) * plotH;
    if (y < padT - 1) break;
    ctx.beginPath();
    ctx.moveTo(padL, y);
    ctx.lineTo(W - padR, y);
    ctx.stroke();
    ctx.fillStyle = "#8b97a4";
    ctx.fillText(`${khz}k`, 6, y + 4);
  }
  ctx.strokeStyle = "#3d4b5c";
  ctx.beginPath();
  ctx.moveTo(padL, padT);
  ctx.lineTo(W - padR, padT);
  ctx.stroke();

  ctx.font = "10px system-ui, sans-serif";
  SPEC_REFS.forEach((ref) => {
    if (ref.hz >= nyq) return;
    const y = padT + (1 - ref.hz / nyq) * plotH;
    ctx.strokeStyle = ref.color;
    ctx.setLineDash([5, 4]);
    ctx.beginPath();
    ctx.moveTo(padL, y);
    ctx.lineTo(W - padR, y);
    ctx.stroke();
    ctx.setLineDash([]);
    const label = t(ref.labelKey);
    const tw = ctx.measureText(label).width;
    const ty = y < padT + 18 ? y + 12 : y - 4;
    ctx.fillStyle = "rgba(11,15,20,0.72)";
    ctx.fillRect(padL + 3, ty - 9, tw + 6, 12);
    ctx.fillStyle = ref.color;
    ctx.fillText(label, padL + 6, ty);
  });

  const cut = Number(d.cutoff_hz);
  if (cut > 0 && cut < nyq) {
    const x = padL + (cut / nyq) * plotW;
    ctx.strokeStyle = "#ff5f56";
    ctx.setLineDash([4, 4]);
    ctx.beginPath();
    ctx.moveTo(x, padT);
    ctx.lineTo(x, padT + plotH);
    ctx.stroke();
    ctx.setLineDash([]);
    ctx.fillStyle = "#ff5f56";
    ctx.fillText(
      t("ui.spectrum.cutoff_k", { freq: (cut / 1000).toFixed(1) }),
      Math.min(x + 3, W - padR - 60),
      padT + 24,
    );
  }

  const total = Math.max(1, Number(d.seconds) || 1);
  ctx.strokeStyle = "#2a3644";
  for (let i = 0; i <= 5; i++) {
    const x = padL + (i / 5) * plotW;
    ctx.beginPath();
    ctx.moveTo(x, padT);
    ctx.lineTo(x, padT + plotH);
    ctx.stroke();
    ctx.fillStyle = "#8b97a4";
    const sec = (i / 5) * total;
    const label = total >= 60 || sec >= 10 ? `${Math.floor(sec / 60)}:${String(Math.floor(sec % 60)).padStart(2, "0")}` : `${sec.toFixed(1)}s`;
    ctx.fillText(label, Math.min(x + 3, W - 34), H - 8);
  }
}

// 全曲频谱要解码整首歌并算时频图，首次请求可能超过默认 45 秒；单独放宽到
// 120 秒，并允许超时后自动重试一次。
const FULL_SPECTRUM_TIMEOUT_MS = 120000;

export function SpectrumModal({ trackId, title, onClose }: { trackId: string; title: string; onClose: () => void }) {
  const [data, setData] = useState<Spectrum | null>(null);
  const [error, setError] = useState("");
  const [tab, setTab] = useState<"wf" | "curve" | "frame">("wf");
  // 单帧谱走 /api/track/spectrum：只算一个窗，秒回，适合快速看一眼。
  const [frame, setFrame] = useState<Spectrum | null>(null);
  const [frameBusy, setFrameBusy] = useState(false);
  const frameInFlight = useRef(false);
  // 单调序号：切曲目时旧请求作废，旧请求的 finally 不能把新请求的在途标记/忙碌态清掉。
  const frameSeq = useRef(0);
  const canvas = useRef<HTMLCanvasElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    const ac = new AbortController();
    // 切曲目立即清掉上一首的全曲谱与旧错误：加载中/失败时不能继续展示上一首的图。
    setData(null);
    setError("");
    // 全曲谱面：一次算出整首的时频谱和平均曲线，两个页签共用。
    // 关闭弹窗/切曲目时中止请求，让后端的排队等待也能响应取消。
    get<Spectrum>(`/api/track/fullspectrum?track=${encodeURIComponent(trackId)}`, ac.signal, FULL_SPECTRUM_TIMEOUT_MS, true)
      .then((d) => {
        if (!cancelled) setData(d);
      })
      .catch((e) => {
        if (!cancelled) {
          setData(null);
          setError((e as Error).message);
        }
      });
    return () => {
      cancelled = true;
      ac.abort();
    };
  }, [trackId]);

  // 换曲目时清掉上一首的单帧结果和在途标记，否则「单帧」页签会一直显示上一首的谱，
  // 或新曲目的请求被旧请求的在途标记挡在门外。
  useEffect(() => {
    frameSeq.current++;
    frameInFlight.current = false;
    setFrame(null);
    setFrameBusy(false);
  }, [trackId]);

  useEffect(() => {
    if (tab !== "frame" || frame || frameInFlight.current) return;
    // 在途标记用 ref：若放进依赖数组，setFrameBusy(true) 会立刻触发 cleanup
    // 把 cancelled 置 true，首个请求的结果被丢弃且 frameBusy 永久卡在 true。
    frameInFlight.current = true;
    const seq = ++frameSeq.current;
    let cancelled = false;
    const ac = new AbortController();
    setFrameBusy(true);
    get<Spectrum>(`/api/track/spectrum?track=${encodeURIComponent(trackId)}`, ac.signal)
      .then((d) => {
        if (!cancelled && seq === frameSeq.current) setFrame(d);
      })
      .catch((e) => {
        if (!cancelled && seq === frameSeq.current) setError((e as Error).message);
      })
      .finally(() => {
        // 只有当前这一轮请求才能放开忙碌态：过期请求不许动新请求的标记。
        if (seq === frameSeq.current) {
          frameInFlight.current = false;
          setFrameBusy(false);
        }
      });
    return () => {
      cancelled = true;
      ac.abort();
    };
  }, [tab, frame, trackId]);

  useEffect(() => {
    const c = canvas.current;
    if (!c || !data) return;
    if (tab === "wf") drawWaterfall(c, data);
    else if (tab === "curve") drawCurve(c, data);
    else if (frame) drawCurve(c, frame);
  }, [data, tab, frame]);

  return (
    <Modal title={t("ui.spectrum.spectrum_analysis")} subtitle={title} onClose={onClose}>
      {error ? <p className="error">{t("ui.spectrum.failed_to_load_spectrum", { err: trText(error) })}</p> : null}
      {!data && !error ? <p className="muted">{t("ui.spectrum.computing_full_track_spectrogram_frame")}</p> : null}
      {data ? (
        <>
          <div className="spec-tabs">
            <button className={`btn ${tab === "wf" ? "" : "ghost"}`} onClick={() => setTab("wf")}>
              {t("ui.spectrum.spectrogram")}</button>
            <button className={`btn ${tab === "curve" ? "" : "ghost"}`} onClick={() => setTab("curve")}>
              {t("ui.spectrum.curve")}</button>
            <button className={`btn ${tab === "frame" ? "" : "ghost"}`} onClick={() => setTab("frame")} title={t("ui.spectrum.analyze_single_1_second_window")}>
              {t("ui.spectrum.single_frame")}</button>
          </div>
          <p className="muted">
            {tab === "frame" && frame
              ? t("ui.spectrum.single_frame_result", { level: levelText(frame) || "—" })
              : levelText(data)
                ? t("ui.spectrum.result", { level: levelText(data) })
                : t("ui.spectrum.read_only_analysis")}
            {data.rate
              ? t("ui.spectrum.sample_rate_k", { rate: (Number(data.rate) / 1000).toFixed(1) })
              : null}
            {data.cutoff_hz && Number(data.cutoff_hz) > 0
              ? t("ui.spectrum.high_frequency_cutoff_hz", { hz: Math.round(Number(data.cutoff_hz)) })
              : null}
            {tab === "wf" && data.seconds
              ? t("ui.spectrum.full_track", { sec: Math.round(Number(data.seconds)) })
              : null}
            {tab === "frame" && frame && frame.start_s
              ? t("ui.spectrum.sample_at", { sec: Math.round(Number(frame.start_s)) })
              : null}
          </p>
          {tab === "frame" && frameBusy ? <p className="muted">{t("ui.spectrum.computing_single_frame_spectrum")}</p> : null}
          <canvas ref={canvas} width={920} height={320} className="spectrum" />
          {tab === "frame" && frame?.reasons?.length ? (
            <p className="muted">
              {t("ui.spectrum.basis", {
                reasons: frame.reasons.map(spectrumReasonLabel).join(t("ui.spectrum.text")),
              })}
            </p>
          ) : null}
          {tab !== "frame" && data.reasons && data.reasons.length ? (
            <p className="muted">
              {t("ui.spectrum.basis", {
                reasons: data.reasons.map(spectrumReasonLabel).join(t("ui.spectrum.text")),
              })}
            </p>
          ) : null}
        </>
      ) : null}
    </Modal>
  );
}

/** 轮询一个后台任务的快照：候选/预览/修复都是任务化的，结果在 summary 里。 */
