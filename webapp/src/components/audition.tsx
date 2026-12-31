/** 试听核对：音频 + 同步歌词面板，点歌词行跳转；边听边点「打点」改这一句的时间轴。 */
import { useEffect, useRef, useState } from "react";
import { get, mediaUrl, post } from "../api/client";
import { useUi } from "../stores/ui";
import { useCanWrite } from "../stores/auth";
import { t } from "../i18n";

type AuditionLine = { t: number; text: string; row: number };

export function TrackAudition({ trackId }: { trackId: string }) {
  const canWrite = useCanWrite();
  const audio = useRef<HTMLAudioElement | null>(null);
  const list = useRef<HTMLDivElement | null>(null);
  const [lines, setLines] = useState<AuditionLine[]>([]);
  const [rows, setRows] = useState<LrcRow[]>([]);
  const [state, setState] = useState<"load" | "ok" | "empty" | "err">("load");
  const [cur, setCur] = useState(-1);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const editVersion = useRef(0);
  const trackRef = useRef(trackId);
  trackRef.current = trackId;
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
    setSaving(false);
    editVersion.current += 1;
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

  // 换歌后回到顶部，避免沿用上一首的滚动位置；打点/保存会更新 lines，不能借机重置滚动。
  useEffect(() => {
    if (list.current) list.current.scrollTop = 0;
  }, [trackId]);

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
    if (!canWrite || saving) return;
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
    editVersion.current += 1;
    setDirty(true);
  };

  const saveLrc = async () => {
    if (!canWrite || !rows.length || saving) return;
    const saveTrack = trackId;
    const saveVersion = editVersion.current;
    const text = rowsToLrc(rows);
    setSaving(true);
    try {
      await post("/api/lrc/save", { id: saveTrack, text, dry_run: false });
      if (trackRef.current !== saveTrack) return;
      useUi.getState().toastOk("时间轴已保存到 .lrc");
      // 保存期间打点按钮禁用；仍用版本号兜底，避免极端情况下清掉新编辑。
      if (editVersion.current === saveVersion) setDirty(false);
    } catch (e) {
      if (trackRef.current !== saveTrack) return;
      useUi.getState().toastErr((e as Error).message);
    } finally {
      if (trackRef.current === saveTrack) setSaving(false);
    }
  };

  const nowText = cur >= 0 && lines[cur] ? lines[cur].text || "♪" : t("ui.audition.press_play_and_lyrics_will");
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
        <label className="audition-vol" title={t("ui.audition.preview_volume")}>
          <span className="muted">{t("ui.audition.volume")}</span>
          <input
            type="range"
            min={0}
            max={1}
            step={0.05}
            value={vol}
            aria-label={t("ui.audition.preview_volume")}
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
          <span className="muted audition-vol-num">{`${Math.round(vol * 100)}%`}</span>
        </label>
        <div className="audition-now">
          <span className="audition-now-line">{nowText}</span>
          <span className="audition-now-meta">
            {state === "ok"
              ? t("ui.audition.lines", { time: nowTime, count: lines.length })
              : t("ui.audition.no_lyrics_yet")}
          </span>
        </div>
      </div>
      <div className="audition-lyrics">
        {state === "load" ? <p className="muted">{t("ui.common.loading_lyrics")}</p> : null}
        {state === "err" ? <p className="error">{t("ui.audition.failed_to_load_lyrics_click")}</p> : null}
        {state === "empty" ? <p className="muted">{t("ui.audition.this_track_has_no_lrc")}</p> : null}
        {state === "ok" ? (
          <>
            <div className="lyric-head">
              <b>{t("ui.audition.lyric_lines", { count: lines.length })}</b>
              {canWrite ? (
                <span>{t("ui.audition.click_line_to_seek_click")}</span>
              ) : (
                <span>{t("ui.audition.read_only_viewer_click_line")}</span>
              )}
              {canWrite && dirty ? (
                <button className="btn tiny primary lyric-save" disabled={saving} onClick={() => void saveLrc()}>
                  {t(saving ? "ui.common.saving" : "ui.audition.save_timing")}
                </button>
              ) : null}
            </div>
            <div className="lyric-scroll" ref={list}>
              {lines.map((l, i) => (
                <div
                  key={l.row}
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
                  title={t("ui.audition.click_here_to_jump_to")}
                >
                  <span className="lyric-time">{fmtTimeMs(l.t * 1000)}</span>
                  <span className="lyric-text">{l.text || "♪"}</span>
                  {canWrite ? (
                    <button
                      className="btn tiny ghost lyric-stamp"
                      disabled={saving}
                      onClick={(e) => {
                        e.stopPropagation();
                        stamp(i);
                      }}
                      title={t("ui.audition.set_this_line_start_to")}
                    >
                      {t("ui.audition.stamp")}</button>
                  ) : null}
                </div>
              ))}
            </div>
            {canWrite && dirty ? <p className="muted">{t("ui.audition.timeline_changed_click_save_timing")}</p> : null}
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

/** 一行 .lrc：ms < 0 表示没有时间轴（空行、[ti:] 等元信息），原样保留写回。
 * 行首可能带多个时间戳（如 [00:12.00][00:15.30]副歌），每个时间戳都要保留。 */
function parseLrc(text: string): LrcRow[] {
  const out: LrcRow[] = [];
  const stampRe = /^\[(\d{1,4}):(\d{1,2}(?:[.:]\d{1,3})?)\]/;
  for (const ln of text.split(/\r?\n/)) {
    let rest = ln;
    const msList: number[] = [];
    for (;;) {
      const m = rest.match(stampRe);
      if (!m) break;
      const sec = Number(m[2].replace(":", "."));
      msList.push(Math.round(Number(m[1]) * 60000 + sec * 1000));
      rest = rest.slice(m[0].length);
    }
    if (!msList.length) {
      out.push({ ms: -1, text: ln });
      continue;
    }
    for (const ms of msList) out.push({ ms, text: rest });
  }
  return out;
}

function lrcStamp(ms: number): string {
  const total = Math.max(0, Math.round(ms));
  const m = Math.floor(total / 60000);
  const sec = Math.floor((total % 60000) / 1000);
  const frac = total % 1000;
  return `[${String(m).padStart(2, "0")}:${String(sec).padStart(2, "0")}.${String(frac).padStart(3, "0")}]`;
}

function rowsToLrc(rows: LrcRow[]): string {
  return rows.map((r) => (r.ms < 0 ? r.text : `${lrcStamp(r.ms)}${r.text}`)).join("\n");
}

