/**
 * 通用组件：提示条、任务条、弹窗、表单字段、频谱图。
 *
 * 都是纯展示组件，不直接取数；需要数据的由调用方传，取数逻辑留在 store 或视图中。
 */
import { ReactNode, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { get, mediaUrl, post } from "./api/client";
import { useStatus, liveJob, jobPercent } from "./stores/status";
import { useUi } from "./stores/ui";
import type { Job, Spectrum } from "./api/types";
import { t as __t, trId } from "./i18n";

/** 频谱判定原因码的中文兜底；英文由词典 ui.reason.<code> 提供。 */
const SPECTRUM_REASON_ZH: Record<string, string> = {
  hf_cliff: "高频陡降",
  hf_cliff_single: "仅单段出现陡降（证据较弱）",
  step_22k: "疑为升频（内容止于 22.05k）",
  step_hint: "可能为升频（截止接近 22.05k）",
  step_24k: "疑为升频（内容止于 24k）",
  step_16k: "疑为升频（内容止于 16k）",
  hf_attenuated: "高频整体衰减",
  hf_attenuated_strong: "高频几乎消失",
  bit_depth_padded: "位深补齐",
  lossy_container: "容器本身是有损格式",
  too_short: "片段太短，无法判定",
  no_signal: "没有可用信号",
  bad_rate: "采样率异常",
  album_mixed_source: "同专辑含其他有损曲目",
};

function spectrumReasonLabel(r: unknown): string {
  const code = String(r || "");
  const zh = SPECTRUM_REASON_ZH[code];
  return zh ? trId("ui.reason." + code, zh) : __t(code);
}

/** 试听核对：音频 + 同步歌词面板，点歌词行跳转；边听边点「打点」改这一句的时间轴。 */
type AuditionLine = { t: number; text: string; row: number };

export function TrackAudition({ trackId }: { trackId: string }) {
  const audio = useRef<HTMLAudioElement | null>(null);
  const list = useRef<HTMLDivElement | null>(null);
  const [lines, setLines] = useState<AuditionLine[]>([]);
  const [rows, setRows] = useState<LrcRow[]>([]);
  const [state, setState] = useState<"load" | "ok" | "empty" | "err">("load");
  const [cur, setCur] = useState(-1);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [vol, setVol] = useState(() => {
    try {
      const raw = localStorage.getItem("mld.auditionVolume");
      // 注意 Number(null) === 0：没有存过值时必须回落到 100%，不能当成静音。
      if (raw == null || raw === "") return 1;
      const v = Number(raw);
      return Number.isFinite(v) && v >= 0 && v <= 1 ? v : 1;
    } catch {
      return 1;
    }
  });

  // 音量分开控：手机浏览器原生播放条没有音量键，这里给一个独立滑杆并记住上次值。
  useEffect(() => {
    if (audio.current) audio.current.volume = vol;
  }, [vol]);

  const applyRows = (next: LrcRow[]) => {
    const timed: AuditionLine[] = [];
    next.forEach((r, row) => {
      if (r.ms >= 0) timed.push({ t: r.ms / 1000, text: r.text, row });
    });
    setRows(next);
    setLines(timed);
    setState(timed.length ? "ok" : "empty");
  };

  useEffect(() => {
    let live = true;
    setState("load");
    setLines([]);
    setRows([]);
    setCur(-1);
    setDirty(false);
    // /api/lyrics 给的是显示用歌词；/api/lrc/edit 给整段原文，打点写回时必须用它，
    // 才能保留 [ti:] 等元信息行和空行，不会只存回带时间轴的那几行。
    Promise.all([
      get<{ lines?: { t: number; text: string }[] }>(`/api/lyrics?track=${encodeURIComponent(trackId)}`).catch(
        () => null,
      ),
      get<{ text?: string }>(`/api/lrc/edit?track_id=${encodeURIComponent(trackId)}`).catch(() => null),
    ]).then(([lyric, raw]) => {
      if (!live) return;
      const parsed = parseLrc(String(raw?.text || "")).filter((r) => r.ms >= 0 || r.text.trim() !== "");
      if (parsed.some((r) => r.ms >= 0)) {
        applyRows(parsed);
        return;
      }
      const ls = (lyric?.lines || []).map((l, i) => ({
        t: Math.max(0, Number(l.t) || 0),
        text: String(l.text || "").replace(/\r/g, ""),
        row: i,
      }));
      if (ls.length) {
        setRows(ls.map((l) => ({ ms: Math.round(l.t * 1000), text: l.text })));
        setLines(ls);
        setState("ok");
        return;
      }
      if (!lyric && !raw) {
        setState("err");
        return;
      }
      setRows([]);
      setLines([]);
      setState("empty");
    });
    return () => {
      live = false;
    };
  }, [trackId]);

  // 换歌、歌词重新加载后回到顶部，避免沿用上一首的滚动位置。
  useEffect(() => {
    if (list.current) list.current.scrollTop = 0;
  }, [trackId, lines]);

  const follow = (i: number) => {
    setCur(i);
    const box = list.current;
    if (!box || i < 0) return;
    const el = box.querySelector<HTMLElement>(`[data-line="${i}"]`);
    if (!el) return;
    // 留一句上文在顶上，当前句整行可见，避免行首被裁掉一半。
    const prev = el.previousElementSibling as HTMLElement | null;
    const prevH = prev ? prev.offsetHeight : 0;
    box.scrollTop = Math.max(0, el.offsetTop - prevH - 4);
  };

  const onTime = () => {
    const a = audio.current;
    if (!a || !lines.length) return;
    const now = a.currentTime;
    let i = -1;
    for (let k = 0; k < lines.length; k += 1) {
      if (lines[k].t <= now + 0.05) i = k;
      else break;
    }
    if (i !== cur) follow(i);
  };

  // 浏览器允许自动播放时，元数据一到位就把当前句对上，不用等第一次 timeupdate。
  const onMeta = () => {
    const a = audio.current;
    if (!a) return;
    a.volume = vol;
    onTime();
  };

  const seek = (sec: number) => {
    const a = audio.current;
    if (!a) return;
    a.currentTime = sec;
    void a.play().catch(() => undefined);
  };

  /** 把第 i 句起点改成当前播放位置；后面的句子按同一差值平移，保留原有间距。 */
  const stamp = (i: number) => {
    const a = audio.current;
    const line = lines[i];
    if (!a || !line) return;
    const base = rows.length ? rows : lines.map((l) => ({ ms: Math.round(l.t * 1000), text: l.text }));
    const row = Math.min(line.row, base.length - 1);
    if (row < 0 || base[row].ms < 0) return;
    const now = Math.round(a.currentTime * 1000);
    const next = base.map((r) => ({ ...r }));
    const delta = now - next[row].ms;
    next[row].ms = now;
    let prev = now;
    for (let j = row + 1; j < next.length; j += 1) {
      if (next[j].ms < 0) continue;
      next[j].ms = Math.max(prev + 1, next[j].ms + delta);
      prev = next[j].ms;
    }
    applyRows(next);
    setDirty(true);
  };

  const saveLrc = async () => {
    if (!rows.length) return;
    setSaving(true);
    try {
      await post("/api/lrc/save", { id: trackId, text: rowsToLrc(rows), dry_run: false });
      useUi.getState().toastOk("时间轴已保存到 .lrc");
      setDirty(false);
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const nowText = cur >= 0 && lines[cur] ? lines[cur].text || "♪" : __t("点播放，歌词会跟着走");
  const nowTime = cur >= 0 && lines[cur] ? `${fmtTime(lines[cur].t)} / ${fmtTime(lines[lines.length - 1]?.t || 0)}` : "—";

  return (
    <div className="audition">
      <div className="audition-main">
        <audio
          ref={audio}
          className="audio"
          controls
          autoPlay
          preload="metadata"
          src={`${mediaUrl("/api/audio")}?track=${encodeURIComponent(trackId)}`}
          onTimeUpdate={onTime}
          onLoadedMetadata={onMeta}
        />
        <label className="audition-vol" title={__t("试听音量")}>
          <span className="muted">{__t("音量")}</span>
          <input
            type="range"
            min={0}
            max={1}
            step={0.05}
            value={vol}
            aria-label={__t("试听音量")}
            onChange={(e) => {
              const v = Math.min(1, Math.max(0, Number(e.target.value) || 0));
              setVol(v);
              try {
                localStorage.setItem("mld.auditionVolume", String(v));
              } catch {
                /* 隐私模式下 localStorage 可能不可写，忽略即可 */
              }
            }}
          />
          <span className="muted audition-vol-num">{__t(`${Math.round(vol * 100)}%`)}</span>
        </label>
        <div className="audition-now">
          <span className="audition-now-line">{nowText}</span>
          <span className="audition-now-meta">
            {__t(state === "ok" ? `${nowTime} · 共 ${lines.length} 句` : "暂无歌词")}
          </span>
        </div>
      </div>
      <div className="audition-lyrics">
        {state === "load" ? <p className="muted">{__t("正在读取歌词…")}</p> : null}
        {state === "err" ? <p className="error">{__t("歌词读取失败，可以点「编辑歌词」重建。")}</p> : null}
        {state === "empty" ? <p className="muted">{__t("这首歌没有 .lrc 歌词，点「智能匹配」或「编辑歌词」补一份。")}</p> : null}
        {state === "ok" ? (
          <>
            <div className="lyric-head">
              <b>{__t(`歌词 ${lines.length} 句`)}</b>
              <span>{__t("点任一句可跳转；点「打点」把该句起点设成当前播放位置")}</span>
              {dirty ? (
                <button className="btn tiny primary lyric-save" disabled={saving} onClick={() => void saveLrc()}>
                  {__t(saving ? "保存中…" : "保存打轴")}
                </button>
              ) : null}
            </div>
            <div className="lyric-scroll" ref={list}>
              {lines.map((l, i) => (
                <div
                  key={`${l.row}-${l.t}-${i}`}
                  role="button"
                  tabIndex={0}
                  data-line={i}
                  className={`lyric-line${i === cur ? " on" : ""}${l.text ? "" : " blank"}`}
                  onClick={() => seek(l.t)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      seek(l.t);
                    }
                  }}
                  title={__t("点这里跳到这一句；点「打点」把这一句的起点设成当前播放位置")}
                >
                  <span className="lyric-time">{__t(fmtTimeMs(l.t * 1000))}</span>
                  <span className="lyric-text">{l.text || "♪"}</span>
                  <button
                    className="btn tiny ghost lyric-stamp"
                    onClick={(e) => {
                      e.stopPropagation();
                      stamp(i);
                    }}
                    title={__t("把这一句的起点改成当前播放位置，后面的句子同步平移")}
                  >
                    {__t("打点")}</button>
                </div>
              ))}
            </div>
            {dirty ? <p className="muted">{__t("时间轴有改动，点「保存打轴」写回同名 .lrc。")}</p> : null}
          </>
        ) : null}
      </div>
    </div>
  );
}

function fmtTime(sec: number) {
  const m = Math.floor(sec / 60);
  const ss = Math.floor(sec % 60);
  return `${m}:${ss < 10 ? "0" : ""}${ss}`;
}

/** 歌词行要用毫米级时间，打点后能看出这一句被改到了哪一刻。 */
function fmtTimeMs(ms: number) {
  const total = Math.max(0, Math.round(ms));
  const m = Math.floor(total / 60000);
  const sec = Math.floor((total % 60000) / 1000);
  const cs = Math.floor((total % 1000) / 10);
  return `${m}:${String(sec).padStart(2, "0")}.${String(cs).padStart(2, "0")}`;
}

type LrcRow = { ms: number; text: string };

/** 一行 .lrc：ms < 0 表示没有时间轴（空行、[ti:] 等元信息），原样保留写回。 */
function parseLrc(text: string): LrcRow[] {
  return text.split(/\r?\n/).map((ln) => {
    const m = ln.match(/^\[(\d{1,4}):(\d{1,2}(?:[.:]\d{1,3})?)\](.*)$/);
    if (!m) return { ms: -1, text: ln };
    const sec = Number(m[2].replace(":", "."));
    return { ms: Math.round(Number(m[1]) * 60000 + sec * 1000), text: m[3] };
  });
}

function lrcStamp(ms: number): string {
  const total = Math.max(0, Math.round(ms));
  const m = Math.floor(total / 60000);
  const sec = Math.floor((total % 60000) / 1000);
  const cs = Math.floor((total % 1000) / 10);
  return `[${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}.${String(cs).padStart(2, "0")}]`;
}

function rowsToLrc(rows: LrcRow[]): string {
  return rows.map((r) => (r.ms < 0 ? r.text : `${lrcStamp(r.ms)}${r.text}`)).join("\n");
}

export function Toasts() {
  const toasts = useUi((s) => s.toasts);
  const dismiss = useUi((s) => s.dismiss);
  return (
    <div className="toasts" role="status" aria-live="polite">
      {toasts.map((t) => (
        <button key={t.id} className={`toast toast-${t.kind}`} onClick={() => dismiss(t.id)}>
          {__t(t.text)}
        </button>
      ))}
    </div>
  );
}

/** 顶部任务条：只显示当前任务，详情去「任务列表」页。 */
export function JobBar() {
  // 之前只读 /api/status 的 job（其实是「最近结束的任务」），扫描跑起来时任务条根本不出现。
  const job = useStatus(liveJob);
  const [busy, setBusy] = useState(false);
  const visible = job && (job.status === "running" || job.status === "cancelling");
  if (!visible) return null;
  const pct = jobPercent(job);
  const count = job.total ? `${job.progress || 0}/${job.total} · ${pct}%` : `${pct}%`;
  const cancel = async () => {
    setBusy(true);
    try {
      await post(`/api/job/cancel`, { id: job.id });
      useUi.getState().toastWarn("已请求取消，当前这一步做完就停");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="jobbar">
      <div className="jobbar-head">
        <strong>{__t(job.title || job.kind || "任务")}</strong>
        <span className="muted">{__t(job.message || job.stage || "")}</span>
        <span className="spacer" />
        <span className="muted">{__t(count)}</span>
        <button className="btn tiny" disabled={busy} onClick={cancel}>
          {__t("取消")}</button>
      </div>
      <div className="progress">
        <div className="bar" style={{ width: `${Math.min(100, Math.max(0, pct))}%` }} />
      </div>
    </div>
  );
}

// 弹窗栈：嵌套弹窗（专辑详情里再开标签/歌词/频谱）按一次 Esc 只关最上层。
const modalStack: symbol[] = [];

export function Modal({
  title,
  subtitle,
  onClose,
  children,
  footer,
}: {
  title: string;
  subtitle?: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
}) {
  const tokenRef = useRef<symbol>(Symbol("modal"));
  useEffect(() => {
    const token = tokenRef.current;
    modalStack.push(token);
    return () => {
      const i = modalStack.lastIndexOf(token);
      if (i >= 0) modalStack.splice(i, 1);
    };
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      const token = tokenRef.current;
      if (modalStack[modalStack.length - 1] !== token) return;
      e.stopImmediatePropagation();
      onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);
  // 弹窗统一 portal 到 body：内层弹窗（频谱/歌词/候选）嵌在外层弹窗里时，
  // 外层 modal 的 backdrop-filter 会成为 fixed 子元素的包含块，把内层裁掉。
  return createPortal(
    <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="modal" role="dialog" aria-modal="true">
        <header className="modal-head">
          <div>
            <h2>{title}</h2>
            {subtitle ? <p className="muted">{subtitle}</p> : null}
          </div>
          <button className="btn tiny" onClick={onClose}>
            {__t("关闭")}</button>
        </header>
        <div className="modal-body">{children}</div>
        {footer ? <footer className="modal-foot">{footer}</footer> : null}
      </div>
    </div>,
    document.body,
  );
}

export type MenuItem = {
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  hint?: string;
  /** 危险动作（写盘 / 覆盖）用红字，和普通动作区分开。 */
  danger?: boolean;
};

/**
 * 曲目动作条：把原来塞进「更多」菜单的动作全部摊成可见按钮。
 * 菜单要分层点开才看得见动作，用户反馈「拿出来比较方便」，于是统一改成平铺；
 * 标签保持完整语义，说明放 title，鼠标不安全（长标签）时也不会再找不到入口。
 */
export function ActionStrip({ items, align = "end" }: { items: MenuItem[]; align?: "start" | "end" }) {
  return (
    <div className={`act-strip${align === "start" ? " act-strip-start" : ""}`}>
      {items.map((it) => (
        <button
          key={it.label}
          className={`btn tiny${it.danger ? " ghost" : ""}`}
          disabled={it.disabled}
          title={__t(it.hint)}
          onClick={() => it.onSelect()}
        >
          {__t(it.label)}
        </button>
      ))}
    </div>
  );
}

/**
 * 「更多」下拉菜单：按钮就地起菜单，面板 portal 到 body 用 fixed 定位。
 *
 * 表格（.table）带 overflow:hidden，直接放在单元格里的浮层会被裁掉，
 * 所以这里量一次按钮位置再画到 body 上，并夹进视口内。
 */
export function MoreMenu({ items, label = "更多" }: { items: MenuItem[]; label?: string }) {
  const anchor = useRef<HTMLButtonElement | null>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  const open = !!pos;
  const usable = items.filter((i) => !i.disabled || i.hint);

  const place = () => {
    const el = anchor.current;
    if (!el) return;
    const r = el.getBoundingClientRect();
    const w = 196;
    const h = Math.min(items.length * 34 + 12, 420);
    const left = Math.min(Math.max(8, r.right - w), window.innerWidth - w - 8);
    const below = r.bottom + 6;
    const top = below + h > window.innerHeight - 8 ? Math.max(8, r.top - h - 6) : below;
    setPos({ top, left });
  };

  useEffect(() => {
    if (!open) return;
    const close = () => setPos(null);
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node | null;
      if (anchor.current?.contains(t)) return;
      if (t && (t as HTMLElement).closest?.(".menu")) return;
      setPos(null);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setPos(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [open]);

  if (!usable.length) return null;

  return (
    <>
      <button
        ref={anchor}
        className="btn tiny ghost"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => (open ? setPos(null) : place())}
      >
        {__t(label)}
      </button>
      {pos
        ? createPortal(
            <div className="menu" role="menu" style={{ top: pos.top, left: pos.left }}>
              {items.map((it) => (
                <button
                  key={it.label}
                  role="menuitem"
                  className={`menu-item ${it.danger ? "danger" : ""}`}
                  disabled={it.disabled}
                  title={__t(it.hint)}
                  onClick={() => {
                    setPos(null);
                    it.onSelect();
                  }}
                >
                  {__t(it.label)}
                </button>
              ))}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}

/** 封面：没有内嵌封面时 /api/cover 会 404，这里统一退回占位符，避免一片破图。 */
export function AlbumCover({ src, alt, className }: { src?: string; alt?: string; className?: string }) {
  const [bad, setBad] = useState(false);
  // src 变化（例如用户改选了新封面）时要清掉上一张图的失败态，否则会一直停在 ♪。
  useEffect(() => {
    setBad(false);
  }, [src]);
  if (!src || bad) return <span className={`cover-placeholder ${className || ""}`}>♪</span>;
  return <img className={className} src={mediaUrl(src)} alt={alt || ""} loading="lazy" onError={() => setBad(true)} />;
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field-label">{__t(label)}</span>
      {children}
      {hint ? <span className="field-hint">{__t(hint)}</span> : null}
    </label>
  );
}

export function Empty({ title, hint, action }: { title: string; hint?: string; action?: ReactNode }) {
  return (
    <div className="empty">
      <p>{__t(title)}</p>
      {hint ? <p className="muted">{__t(hint)}</p> : null}
      {action}
    </div>
  );
}

export function Badge({ kind, children }: { kind: "ok" | "warn" | "bad" | "info" | "muted"; children: ReactNode }) {
  return <span className={`badge badge-${kind}`}>{children}</span>;
}

/** 频谱图：两个页签共用一次「全曲谱面」请求——时频谱看整首形态，曲线看全曲平均谱。 */
const LEVEL_TEXT: Record<string, string> = { ok: "无损", suspect: "可疑", fake: "假无损", unknown: "未判定" };

function levelText(d: Spectrum): string {
  const lv = d.level || d.stored_level || "";
  return LEVEL_TEXT[lv] || lv;
}

/** 两条固定参考线：16k 是 128k MP3 的常见截止，21.5k 是判据里的有损上限。 */
const SPEC_REFS = [
  { hz: 16000, color: "#7d8b99", label: "128k 截止" },
  { hz: 21500, color: "#c08a3e", label: "有损上限 21.5k" },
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
    const tw = ctx.measureText(ref.label).width;
    ctx.fillStyle = ref.color;
    ctx.fillText(ref.label, Math.min(x + 3, W - padR - tw - 2), padT + 10 + i * 13);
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
    const label = `截止 ${(cut / 1000).toFixed(1)}k`;
    const lw = ctx.measureText(label).width;
    ctx.fillStyle = "#ff5f56";
    ctx.fillText(label, Math.min(xOf(cut) + 4, W - padR - lw - 2), padT + 36);
  }

  ctx.fillStyle = "#7b8794";
  const nyqText = `奈奎斯特 ${(nyq / 1000).toFixed(1)}k`;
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
  const raw = atob(String(d.data || ""));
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
    const tw = ctx.measureText(ref.label).width;
    const ty = y < padT + 18 ? y + 12 : y - 4;
    ctx.fillStyle = "rgba(11,15,20,0.72)";
    ctx.fillRect(padL + 3, ty - 9, tw + 6, 12);
    ctx.fillStyle = ref.color;
    ctx.fillText(ref.label, padL + 6, ty);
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
    ctx.fillText(`截止 ${(cut / 1000).toFixed(1)}k`, Math.min(x + 3, W - padR - 60), padT + 24);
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

export function SpectrumModal({ trackId, title, onClose }: { trackId: string; title: string; onClose: () => void }) {
  const [data, setData] = useState<Spectrum | null>(null);
  const [error, setError] = useState("");
  const [tab, setTab] = useState<"wf" | "curve" | "frame">("wf");
  // 单帧谱走 /api/track/spectrum（旧 UI 的入口）：只算一个窗，秒回，适合快速看一眼。
  const [frame, setFrame] = useState<Spectrum | null>(null);
  const [frameBusy, setFrameBusy] = useState(false);
  const frameInFlight = useRef(false);
  // 单调序号：切曲目时旧请求作废，旧请求的 finally 不能把新请求的在途标记/忙碌态清掉。
  const frameSeq = useRef(0);
  const canvas = useRef<HTMLCanvasElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    const ac = new AbortController();
    // 全曲谱面：一次算出整首的时频谱和平均曲线，两个页签共用。
    // 关闭弹窗/切曲目时中止请求，让后端的排队等待也能响应取消。
    get<Spectrum>(`/api/track/fullspectrum?track=${encodeURIComponent(trackId)}`, ac.signal)
      .then((d) => {
        if (!cancelled) setData(d);
      })
      .catch((e) => {
        if (!cancelled) setError((e as Error).message);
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
    setError("");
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
    <Modal title={__t("频谱分析")} subtitle={title} onClose={onClose}>
      {error ? <p className="error">{__t("频谱加载失败：{err}", { err: __t(error) })}</p> : null}
      {!data && !error ? <p className="muted">{__t("正在计算全曲谱面…（整首逐帧分析，约 1–5 秒）")}</p> : null}
      {data ? (
        <>
          <div className="spec-tabs">
            <button className={`btn ${tab === "wf" ? "" : "ghost"}`} onClick={() => setTab("wf")}>
              {__t("时频谱")}</button>
            <button className={`btn ${tab === "curve" ? "" : "ghost"}`} onClick={() => setTab("curve")}>
              {__t("曲线")}</button>
            <button className={`btn ${tab === "frame" ? "" : "ghost"}`} onClick={() => setTab("frame")} title={__t("只算一个 1 秒窗，秒回")}>
              {__t("单帧")}</button>
          </div>
          <p className="muted">
            {__t(tab === "frame" && frame ? `单帧结论：${levelText(frame) || "—"}` : levelText(data) ? `结论：${levelText(data)}` : "只读分析，不改动文件。")}
            {__t(data.rate ? ` · 采样率 ${(Number(data.rate) / 1000).toFixed(1)}k` : "")}
            {__t(data.cutoff_hz && Number(data.cutoff_hz) > 0 ? ` · 高频截止 ${Math.round(Number(data.cutoff_hz))} Hz` : "")}
            {__t(tab === "wf" && data.seconds ? ` · 全曲 ${Math.round(Number(data.seconds))} 秒` : "")}
            {__t(tab === "frame" && frame && frame.start_s ? ` · 取样于 ${Math.round(Number(frame.start_s))} 秒` : "")}
          </p>
          {tab === "frame" && frameBusy ? <p className="muted">{__t("正在算单帧谱…")}</p> : null}
          <canvas ref={canvas} width={920} height={320} className="spectrum" />
          {tab === "frame" && frame?.reasons?.length ? (
            <p className="muted">
              {__t("依据：{reasons}", {
                reasons: frame.reasons.map(spectrumReasonLabel).join(__t("、")),
              })}
            </p>
          ) : null}
          {tab !== "frame" && data.reasons && data.reasons.length ? (
            <p className="muted">
              {__t("依据：{reasons}", {
                reasons: data.reasons.map(spectrumReasonLabel).join(__t("、")),
              })}
            </p>
          ) : null}
        </>
      ) : null}
    </Modal>
  );
}

/** 轮询一个后台任务的快照：候选/预览/修复都是任务化的，结果在 summary 里。 */
export function useJob(jobId: string | null) {
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    // 切换/清空 jobId 时不能保留上一个任务的快照或错误，否则弹窗会继续显示旧任务。
    setJob(null);
    setError("");
    if (!jobId) return;
    let cancelled = false;
    let timer = 0;
    let failures = 0;
    const tick = async () => {
      try {
        const data = await get<Job>(`/api/job?id=${encodeURIComponent(jobId)}`);
        if (cancelled) return;
        failures = 0;
        setJob(data);
        setError("");
        const st = String(data.status || "");
        if (st !== "running" && st !== "queued") return;
      } catch (e) {
        if (cancelled) return;
        failures += 1;
        setError((e as Error).message);
        // 网络抖动不应让轮询永久停摆：按 1.2s × 1.5^n 退避重试，上限 5s。
      }
      const delay = Math.min(5000, Math.round(1200 * Math.pow(1.5, failures)));
      timer = window.setTimeout(tick, delay);
    };
    void tick();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [jobId]);
  return { job, error };
}

/** 极简异步加载：视图里大量「拉一次、可重试」的场景，不必各写一套 useState。 */
export function useAsync<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [state, setState] = useState<{ loading: boolean; error: string; data: T | null }>({
    loading: true,
    error: "",
    data: null,
  });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setState((s) => ({ ...s, loading: true, error: "" }));
    fn()
      .then((data) => !cancelled && setState({ loading: false, error: "", data }))
      .catch((e) => !cancelled && setState({ loading: false, error: (e as Error).message, data: null }));
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);
  return { ...state, reload: () => setTick((n) => n + 1) };
}
