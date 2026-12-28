/** 整张歌词对比（也是卡片「下载歌词」的预览弹窗）：打开即逐首检索，本地与平台并排对照。 */
import { useCallback, useEffect, useRef, useState } from "react";
import { post } from "../../api/client";
import { Badge, Modal, useJob } from "../../components";
import { useUi } from "../../stores/ui";
import { jobPercent } from "../../stores/status";
import type { Job } from "../../api/types";
import { jobBusy, n, pickList, s, type Row } from "./common";
import { PV_PICKABLE, pvLines, pvMeta, pvPct, type PVItem } from "./lyricsPreview";
import { t, trText } from "../../i18n";

export function AlbumPreviewModal({
  album,
  onClose,
  title = "歌词对比",
}: {
  album: { id: string; name: string };
  onClose: () => void;
  /** 从卡片「下载歌词」进来时标题用「下载歌词」，从「歌词对比」进来时用默认标题。 */
  title?: string;
}) {
  const [jobId, setJobId] = useState<string | null>(null);
  const [busy, setBusy] = useState("");
  const [startErr, setStartErr] = useState("");
  const [sel, setSel] = useState<Set<string>>(new Set());
  const initRef = useRef<string | null>(null);
  const autoRef = useRef<string | null>(null);
  const { job, error } = useJob(jobId);

  // 打开即检索：不再要求先点「生成预览」。同一张专辑只自动发一次任务，
  // 失败时保留「重新检索」按钮，避免弹窗一打开就反复建任务。
  const start = useCallback(async () => {
    setBusy("start");
    setStartErr("");
    try {
      const j = await post<Job>("/api/album/download/preview", { album_id: album.id });
      setJobId(j.id);
    } catch (e) {
      setStartErr((e as Error).message);
    } finally {
      setBusy("");
    }
  }, [album.id]);

  useEffect(() => {
    if (autoRef.current === album.id) return;
    autoRef.current = album.id;
    void start();
  }, [album.id, start]);

  const summary = (job?.summary || {}) as Row;
  const items = pickList(summary, ["items", "rows"]) as unknown as PVItem[];
  const counts = (summary.counts || {}) as Row;
  const platform = (summary.platform || {}) as Row;
  const matched = summary.matched === true;
  const done = !!job && !jobBusy(job);
  const pickable = items.filter((it) => PV_PICKABLE.includes(it.action || ""));
  // 对比区展示所有非纯音乐曲目，不再按「差异大/差异小」过滤：
  // 差异小（skip）和已锁定曲目也有完整的本地/候选歌词，用户要看得到。
  const compareItems = items.filter((it) => it.action !== "instrumental");

  // 预览出来时默认勾选「缺歌词」的曲目：这些本来就要写盘，逐首确认一遍再执行。
  useEffect(() => {
    if (!done || !job || initRef.current === job.id) return;
    initRef.current = job.id;
    setSel(new Set(items.filter((it) => it.action === "download").map((it) => it.id)));
  }, [done, job, items]);

  const toggle = (id: string) => {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const download = async () => {
    if (!sel.size) {
      useUi.getState().toastWarn("先勾选要下载的曲目");
      return;
    }
    setBusy("download");
    try {
      // mode=selected：只补勾选的；已有歌词的曲目要显式列进 overwrite_ids 才会覆盖。
      await post("/api/download", {
        ids: Array.from(sel),
        mode: "selected",
        overwrite_ids: items.filter((it) => sel.has(it.id) && it.status !== "missing").map((it) => it.id),
      });
      useUi.getState().toastOk(`已提交歌词下载：${sel.size} 首，进度见任务条`);
      onClose();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const allPickable = pickable.length === sel.size && pickable.length > 0;

  return (
    <Modal
      title={trText(title)}
      subtitle={`${album.name}${platform.name ? ` · ${s(platform.source)} · ${s(platform.name)}` : ""}`}
      onClose={onClose}
      footer={
        <>
          <span className="muted pv-count">
            {t("ui.album_preview_modal.tracks_compared_writable_selected", { total: items.length, cmp: compareItems.length, pick: pickable.length, sel: sel.size })}
          </span>
          <button className="btn ghost" disabled={!pickable.length} onClick={() => setSel(allPickable ? new Set() : new Set(pickable.map((it) => it.id)))}>
            {t(allPickable ? "ui.common.deselect_all" : "ui.common.select_all_writable")}
          </button>
          <button className="btn primary" disabled={!sel.size || busy === "download"} onClick={() => void download()}>
            {sel.size ? t("ui.common.download_tracks", { n: sel.size }) : t("ui.common.download")}
          </button>
        </>
      }
    >
      {error ? <p className="error">{trText(error)}</p> : null}
      {startErr ? (
        <div className="empty">
          <p>{t("ui.album_preview_modal.search_failed", { error: startErr })}</p>
          <button className="btn" disabled={busy === "start"} onClick={() => void start()}>
            {t("ui.common.search_again")}</button>
        </div>
      ) : null}
      {!startErr && !job && busy === "start" ? <p className="muted">{t("ui.album_preview_modal.opening_lyrics_compare_searching_platform")}</p> : null}
      {jobBusy(job) ? <p className="muted">{t("ui.album_preview_modal.searching_platform_lyrics_track_by", { pct: jobPercent(job) })}</p> : null}
      {done && !matched ? (
        <div className="empty">
          <p>{trText(s(summary.message)) || t("ui.album_preview_modal.this_album_is_not_matched")}</p>
          <p className="muted">{t("ui.common.click_match_album_to_link")}</p>
        </div>
      ) : null}
      {done && matched ? (
        <>
          <p className="pv-sum">
            {t("ui.album_preview_modal.missing_lyrics_large_diff_confirm", { a: n(counts.missing), b: n(counts.cover), c: n(counts.skip), d: n(counts.locked), e: n(counts.no_candidate) })}
          </p>
          <div className="pv-layout">
            <aside className="pv-tracks">
              <div className="pv-tracks-head">
                <b>{t("ui.album_preview_modal.whole_album_tracks", { n: items.length })}</b>
                <span className="muted">{t("ui.album_preview_modal.tick_tracks_to_write_this")}</span>
              </div>
              <div className="pv-track-scroll">
                {items.map((it) => {
                  const meta = pvMeta(it);
                  const can = PV_PICKABLE.includes(it.action || "");
                  return (
                    <label key={it.id} className={`pv-track${sel.has(it.id) ? " on" : ""}${can ? "" : " off"}`}>
                      <input type="checkbox" checked={sel.has(it.id)} disabled={!can} onChange={() => toggle(it.id)} />
                      <span className="pv-track-name ellipsis" title={it.name}>
                        {it.name || t("ui.common.untitled")}
                      </span>
                      <Badge kind={meta.kind}>{meta.labelKey ? t(meta.labelKey) : trText(meta.label)}</Badge>
                    </label>
                  );
                })}
              </div>
            </aside>
            <section className="pv-compare">
              {compareItems.length ? (
                compareItems.map((it) => {
                  const local = it.local || {};
                  const cand = it.candidate;
                  const diff = it.diff;
                  const meta = pvMeta(it);
                  const can = PV_PICKABLE.includes(it.action || "");
                  const localMeta =
                    it.status === "missing"
                      ? "本地暂无 .lrc"
                      : `本地 ${n(local.lines)} 行 · 覆盖 ${pvPct(local.coverage)}${Number(local.coverage || 0) <= 0.01 ? " · 无时间轴" : ""}`;
                  const candMeta = cand
                    ? `${s(cand.source) || "平台"} · ${(Number(cand.score) || 0).toFixed(1)} 分 · ${n(cand.lines)} 行 · 覆盖 ${pvPct(cand.coverage)}`
                    : "平台没有可用候选";
                  const diffText = diff
                    ? `相似度 ${pvPct(diff.sim)} · 行数差 ${diff.line_delta && diff.line_delta > 0 ? "+" : ""}${n(diff.line_delta)} · 时间轴覆盖 ${pvPct(diff.coverage_before)} → ${pvPct(diff.coverage_after)}${diff.upgrade ? " · 正文基本一致，候选可补时间轴" : ""}`
                    : s(it.reason);
                  const rowSel = sel.has(it.id);
                  return (
                    <div key={it.id} className={`pv-row${rowSel ? " on" : ""}${can ? "" : " off"}`}>
                      <div className="pv-row-head">
                        <label className="pv-row-pick">
                          <input type="checkbox" checked={rowSel} disabled={!can} onChange={() => toggle(it.id)} />
                          <strong className="ellipsis">{it.name || t("ui.common.untitled")}</strong>
                        </label>
                        <Badge kind={meta.kind}>{meta.labelKey ? t(meta.labelKey) : trText(meta.label)}</Badge>
                      </div>
                      <p className="pv-diff">{trText(diffText)}</p>
                      <div className="pv-sides">
                        <div className="pv-side">
                          <div className="pv-side-head">
                            <span className="pv-side-label">{t("ui.album_preview_modal.local_lyrics")}</span>
                            <span className="muted">{trText(localMeta)}</span>
                          </div>
                          <div className="pv-lines">
                            {pvLines(local.text).length ? (
                              pvLines(local.text).map((l, i) => (
                                <div key={i} className="pv-line">
                                  <span className="pv-line-time">{l.time}</span>
                                  <span className="pv-line-text">{l.body}</span>
                                </div>
                              ))
                            ) : (
                              <p className="muted">{t("ui.album_preview_modal.no_local_lrc_platform_lyrics")}</p>
                            )}
                          </div>
                        </div>
                        <div className="pv-side remote">
                          <div className="pv-side-head">
                            <span className="pv-side-label">{t("ui.album_preview_modal.platform_candidate")}</span>
                            <span className="muted">{trText(candMeta)}</span>
                          </div>
                          <div className="pv-lines">
                            {pvLines(cand?.text).length ? (
                              pvLines(cand?.text).map((l, i) => (
                                <div key={i} className="pv-line">
                                  <span className="pv-line-time">{l.time}</span>
                                  <span className="pv-line-text">{l.body}</span>
                                </div>
                              ))
                            ) : (
                              <p className="muted">{t("ui.album_preview_modal.no_usable_candidate")}{trText(s(it.reason))}</p>
                            )}
                          </div>
                        </div>
                      </div>
                    </div>
                  );
                })
              ) : (
                <div className="empty">
                  <p>{t("ui.common.no_comparable_lyrics_entries_for")}</p>
                </div>
              )}
            </section>
          </div>
        </>
      ) : null}
    </Modal>
  );
}
