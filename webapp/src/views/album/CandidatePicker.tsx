/** 候选检索：任务化检索多平台，采用时把正文一起回传，平台限流也不会白检一次。 */
import { useEffect, useState } from "react";
import { get, post } from "../../api/client";
import { Badge, Modal, useJob } from "../../components";
import { useUi } from "../../stores/ui";
import { jobPercent } from "../../stores/status";
import type { Job, Track } from "../../api/types";
import { jobBusy, pickList, s, type Row } from "./common";
import { t, trText } from "../../i18n";

export function CandidatePicker({ track, onClose, onSaved }: { track: Track; onClose: () => void; onSaved: () => void }) {
  const rec = track as unknown as Row;
  const [jobId, setJobId] = useState<string | null>(null);
  const [busy, setBusy] = useState("");
  const [touched, setTouched] = useState(false);
  const [srcs, setSrcs] = useState<{ name: string; label: string; enabled: boolean }[]>([]);
  const [pick, setPick] = useState<Record<string, boolean>>({});
  const [openText, setOpenText] = useState<Record<string, boolean>>({});
  const { job, error } = useJob(jobId);

  useEffect(() => {
    let live = true;
    get<{ list?: { name?: string; label?: string; enabled?: boolean }[] }>("/api/sources")
      .then((d) => {
        if (!live) return;
        const list = (d.list || [])
          .map((x) => ({ name: s(x.name), label: s(x.label) || s(x.name), enabled: x.enabled !== false }))
          .filter((x) => x.name);
        setSrcs(list);
        setPick(Object.fromEntries(list.filter((x) => x.enabled).map((x) => [x.name, true])));
      })
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, []);

  const start = async () => {
    const chosen = srcs.filter((x) => x.enabled && pick[x.name]).map((x) => x.name);
    if (srcs.length && !chosen.length) {
      useUi.getState().toastWarn("至少勾选一个检索平台");
      return;
    }
    setBusy("start");
    try {
      const qs = [`track_id=${encodeURIComponent(track.id)}`];
      if (chosen.length && chosen.length < srcs.filter((x) => x.enabled).length) qs.push(`sources=${chosen.join(",")}`);
      const j = await post<Job>(`/api/candidates?${qs.join("&")}`);
      setJobId(j.id);
      setTouched(true);
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const use = async (c: Row) => {
    setBusy("use");
    try {
      await post<Job>("/api/candidates/save", {
        track_id: track.id,
        choice: { source: s(c.source), id: s(c.id), text: s(c.text) },
        dry_run: false,
      });
      // 不能把 jobId 换成写入任务的 id：候选列表来自检索任务的 summary，
      // 换掉后 summary 里没有 candidates，列表清空并误报「没有检索到可用候选」。
      useUi.getState().toastOk("已提交写入，进度见任务条");
      onSaved();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const cands = pickList(job?.summary, ["candidates", "items", "results"]);
  const done = touched && job && !jobBusy(job);

  return (
    <Modal
      title={t("ui.album_candidate_picker.lyric_candidates")}
      subtitle={`${track.title || track.name} · ${rec.artist || track.artist || ""}`}
      onClose={onClose}
      footer={
        <button className="btn" disabled={busy === "start"} onClick={() => void start()}>
          {t(cands.length ? "ui.common.search_again" : "ui.common.search")}
        </button>
      }
    >
      {srcs.length ? (
        <div className="src-pick">
          <span className="field-label">{t("ui.album_candidate_picker.search_platforms")}</span>
          {srcs.map((x) => (
            <button
              key={x.name}
              type="button"
              className={`chip${x.enabled && pick[x.name] ? " active" : ""}`}
              disabled={!x.enabled}
              title={x.enabled ? "" : t("ui.album_candidate_picker.this_platform_is_disabled_in")}
              onClick={() => setPick((p) => ({ ...p, [x.name]: !p[x.name] }))}
            >
              {trText(x.label)}
            </button>
          ))}
        </div>
      ) : null}
      {error ? <p className="error">{trText(error)}</p> : null}
      {jobBusy(job) ? <p className="muted">{t("ui.album_candidate_picker.searching", { pct: jobPercent(job) })}</p> : null}
      {done && !cands.length ? <p className="muted">{t("ui.album_candidate_picker.no_usable_candidates_found_try")}</p> : null}
      {cands.length ? (
        <div className="rows">
          {cands.map((c, i) => (
            <div key={`${s(c.source)}-${s(c.id)}-${i}`} className="row">
              <div className="row-main">
                <strong className="ellipsis">{s(c.title) || s(c.name) || t("ui.common.untitled")}</strong>
                <span className="muted ellipsis">{s(c.artist) || t("ui.common.unknown")}{" · "}{s(c.album) || t("ui.album_candidate_picker.no_album")}{" · "}{s(c.source)}</span>
                {Array.isArray(c.reasons) ? <span className="muted ellipsis">{trText(c.reasons.slice(0, 2).join("；"))}</span> : null}
              </div>
              <div className="row-tags">
                {c.recommended ? <Badge kind="ok">{t("ui.album_candidate_picker.recommended")}</Badge> : null}
                {c.final_score ? <span className="muted">{t("ui.common.pts", { score: Math.round(Number(c.final_score)) })}</span> : null}
                {c.duration ? <span className="muted">{`${Math.round(Number(c.duration))}s`}</span> : null}
                {s(c.text) ? <Badge kind="info">{t("ui.album_candidate_picker.has_lyrics")}</Badge> : <Badge kind="warn">{t("ui.album_candidate_picker.need_one_more_fetch")}</Badge>}
              </div>
              {openText[`${s(c.source)}-${s(c.id)}-${i}`] && s(c.text) ? (
                <pre className="cand-lyrics">{s(c.text).split("\n").slice(0, 12).join("\n")}</pre>
              ) : null}
              <div className="row-actions">
                {s(c.text) ? (
                  <button
                    className="btn tiny ghost"
                    onClick={() => {
                      const k = `${s(c.source)}-${s(c.id)}-${i}`;
                      setOpenText((o) => ({ ...o, [k]: !o[k] }));
                    }}
                  >
                    {t(openText[`${s(c.source)}-${s(c.id)}-${i}`] ? "ui.common.hide_lyrics" : "ui.common.view_lyrics")}
                  </button>
                ) : null}
                <button className="btn tiny primary" disabled={busy === "use"} onClick={() => void use(c)}>
                  {t("ui.common.use_this")}</button>
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </Modal>
  );
}
