/** 目录视图「下载歌词」：按所选曲目所属专辑逐张检索，列出本地/平台行数并可展开歌词，勾选后写盘。 */
import { useEffect, useState } from "react";
import { post, waitJob } from "../../api/client";
import { Badge, Modal } from "../../components";
import { useUi } from "../../stores/ui";
import type { Job, Track } from "../../api/types";
import { n, pickList, s, type Row } from "./common";
import { PV_PICKABLE, pvLines, pvMeta, type PVItem } from "./lyricsPreview";
import { t, trText } from "../../i18n";

export function LyricsListModal({
  tracks,
  onClose,
  onDone,
}: {
  tracks: Track[];
  onClose: () => void;
  onDone?: () => void;
}) {
  const [items, setItems] = useState<PVItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState("");
  const [openText, setOpenText] = useState<Record<string, boolean>>({});

  useEffect(() => {
    const ac = new AbortController();
    let live = true;
    (async () => {
      const ids = new Set(tracks.map((t) => t.id));
      const albumIds = Array.from(new Set(tracks.map((t) => s(t.album_id)).filter(Boolean)));
      if (!albumIds.length) {
        setError("所选曲目没有所属专辑，无法检索平台歌词");
        setLoading(false);
        return;
      }
      type Outcome = { job: Job | null; err: string };
      const outcomes: Outcome[] = albumIds.map(() => ({ job: null, err: "" }));
      // 后端预览任务共用队列（上限 8）：一次全并发会把排在后面的专辑顶成 429，
      // 并让 Promise.all 整体失败丢掉已完成的结果。限制 4 路并发，单张失败只记该专辑。
      let cursor = 0;
      const worker = async () => {
        for (;;) {
          if (ac.signal.aborted) return;
          const i = cursor++;
          if (i >= albumIds.length) return;
          const aid = albumIds[i];
          try {
            const j = await post<Job>("/api/album/download/preview", { album_id: aid });
            outcomes[i] = { job: await waitJob(j.id, 120000, ac.signal), err: "" };
          } catch (e) {
            outcomes[i] = { job: null, err: (e as Error).message };
          }
        }
      };
      await Promise.all(Array.from({ length: Math.min(4, albumIds.length) }, () => worker()));
      if (!live) return;
      const merged: PVItem[] = [];
      const errs: string[] = [];
      outcomes.forEach((o, i) => {
        const j = o.job;
        if (o.err) {
          errs.push(`专辑 ${albumIds[i]}：${o.err}`);
          return;
        }
        if (!j) {
          errs.push(`专辑 ${albumIds[i]} 检索超时`);
          return;
        }
        const sum = (j.summary || {}) as Row;
        if (j.status === "failed" || j.status === "error") {
          errs.push(s(sum.message) || j.message || `专辑 ${albumIds[i]} 检索失败`);
          return;
        }
        const rows = pickList(sum, ["items", "rows"]) as unknown as PVItem[];
        if (sum.matched !== true) {
          errs.push(s(sum.message) || "所选曲目的专辑还没有匹配平台专辑，先回专辑页点「匹配专辑」");
        }
        rows.forEach((it) => {
          if (ids.has(it.id)) merged.push(it);
        });
      });
      setItems(merged);
      setError(errs.join("；"));
      setSel(new Set(merged.filter((it) => it.action === "download").map((it) => it.id)));
    })()
      .catch((e) => {
        if (live) setError((e as Error).message);
      })
      .finally(() => {
        if (live) setLoading(false);
      });
    return () => {
      live = false;
      ac.abort();
    };
    // 只在打开弹窗时检索一次，tracks 变化（重新勾选）由调用方关掉重开。
    // 不用 startedRef 挡重复执行：React 18 StrictMode 开发模式下「执行→清理→再执行」
    // 会把第一轮置成非 live，第二轮又被 ref 挡住，结果永远不回填、弹窗停在加载中。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pickable = items.filter((it) => PV_PICKABLE.includes(it.action || ""));
  const toggle = (id: string) => {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  const allPickable = pickable.length > 0 && pickable.length === sel.size;

  const download = async () => {
    if (!sel.size) {
      useUi.getState().toastWarn("先勾选要下载的曲目");
      return;
    }
    setBusy("download");
    try {
      await post("/api/download", {
        ids: Array.from(sel),
        mode: "selected",
        overwrite_ids: items.filter((it) => sel.has(it.id) && it.status !== "missing").map((it) => it.id),
      });
      useUi.getState().toastOk(`已提交歌词下载：${sel.size} 首，进度见任务条`);
      onDone?.();
      onClose();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <Modal
      title={t("ui.common.download_lyrics")}
      subtitle={t("ui.album_lyrics_list_modal.selected_tick_tracks_to_write", { n: tracks.length })}
      onClose={onClose}
      footer={
        <>
          <span className="muted pv-count">{t("ui.album_lyrics_list_modal.writable_selected", { n: pickable.length, sel: sel.size })}</span>
          <button
            className="btn ghost"
            disabled={!pickable.length}
            onClick={() => setSel(allPickable ? new Set() : new Set(pickable.map((it) => it.id)))}
          >
            {t(allPickable ? "ui.common.deselect_all" : "ui.common.select_all_writable")}
          </button>
          <button className="btn primary" disabled={!sel.size || busy === "download"} onClick={() => void download()}>
            {sel.size ? t("ui.common.download_tracks", { n: sel.size }) : t("ui.common.download")}
          </button>
        </>
      }
    >
      {loading ? <p className="muted">{t("ui.album_lyrics_list_modal.searching_platform_lyrics_track_by")}</p> : null}
      {!loading && error ? <p className="error">{trText(error)}</p> : null}
      {!loading && !items.length && !error ? <p className="muted">{t("ui.common.no_downloadable_lyrics_candidates_for")}</p> : null}
      {items.length ? (
        <div className="rows">
          {items.map((it) => {
            const meta = pvMeta(it);
            const can = PV_PICKABLE.includes(it.action || "");
            const cand = it.candidate;
            const open = !!openText[it.id];
            const text = s(cand?.text) || s(it.local?.text);
            const score = Number(cand?.score) || 0;
            return (
              <div key={it.id} className={`row${sel.has(it.id) ? " pv-pick-on" : ""}`}>
                <div className="row-main">
                  <label className="pv-row-pick">
                    <input type="checkbox" checked={sel.has(it.id)} disabled={!can} onChange={() => toggle(it.id)} />
                    <strong className="ellipsis">{it.name || t("ui.common.untitled")}</strong>
                  </label>
                  <span className="muted ellipsis">
                    {t("ui.album_lyrics_list_modal.local_lines_platform_candidates_lines", { local: n(it.local?.lines), cand: n(cand?.lines) })}
                    {cand?.source ? `（${s(cand.source)}${score ? ` · ${t("ui.common.pts", { score: score.toFixed(1) })}` : ""}）` : ""}
                    {it.reason ? ` · ${trText(s(it.reason))}` : ""}
                  </span>
                </div>
                <div className="row-tags">
                  <Badge kind={meta.kind}>{meta.labelKey ? t(meta.labelKey) : trText(meta.label)}</Badge>
                </div>
                <div className="row-actions">
                  {text ? (
                    <button
                      type="button"
                      className="btn tiny ghost"
                      onClick={() => setOpenText((o) => ({ ...o, [it.id]: !o[it.id] }))}
                    >
                      {t(open ? "ui.common.hide_lyrics" : "ui.common.view_lyrics")}
                    </button>
                  ) : null}
                </div>
                {open && text ? (
                  <pre className="cand-lyrics">
                    {pvLines(text)
                      .map((l) => `${l.time ? `${l.time} ` : ""}${l.body}`)
                      .join("\n")}
                  </pre>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}
    </Modal>
  );
}
