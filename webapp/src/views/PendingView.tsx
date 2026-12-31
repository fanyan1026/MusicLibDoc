/**
 * 待整理项：预览整理结果，按源目录分组，逐条入库或整批开跑。
 *
 * 预览只算目标路径不动文件；真正落位走 /api/organize/one（单条）与 /api/organize/run（整批），
 * 两者都由服务端再校验一遍目标在库内、源存在，前端改路径不能绕过。
 */
import { useMemo, useRef, useState } from "react";
import { post } from "../api/client";
import { Badge, Empty, Modal } from "../components";
import { useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import type { OrganizeOutcomeReply, OrganizeRow } from "../api/types";
import TagEditorModal from "./shared/TagEditorModal";
import { t, trOrganizeNote, trResponseWarning, trText } from "../i18n";

export default function PendingView() {
  const viewer = useAuth((s) => s.viewer);
  const { pending, pendingError, pendingLoading, folder, setFolder, loadPending } = useTools();
  const [busy, setBusy] = useState(false);
  const [ingesting, setIngesting] = useState<Set<string>>(new Set());
  const ingestLock = useRef<Set<string>>(new Set());
  const [editing, setEditing] = useState<OrganizeRow | null>(null);
  const [dst, setDst] = useState("");
  const [tagRow, setTagRow] = useState<OrganizeRow | null>(null);
  const [tagBatch, setTagBatch] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  const rows = useMemo(() => {
    const all = pending?.items || [];
    if (!folder) return all;
    // 目录边界：/music/AB 不能命中 /music/ABC；folder 已是正斜杠写法。
    const prefix = folder.endsWith("/") ? folder : folder + "/";
    return all.filter((r) => {
      const p = (r.src || "").replace(/\\/g, "/");
      return p === folder || p.startsWith(prefix);
    });
  }, [pending, folder]);

  const summary = pending?.summary || {};
  const previewShown = summary.total ?? pending?.items?.length ?? 0;
  const inboxTotal = summary.inbox_total ?? previewShown;
  const truncated = !!summary.truncated && inboxTotal > previewShown;
  // Windows 路径统一用正斜杠做选择键，避免复选框与提交集合用两种写法对不上。
  const pickKey = (src?: string) => (src || "").replace(/\\/g, "/");
  const selectedSrcs = rows.filter((r) => pickKey(r.src) && selected.has(pickKey(r.src))).map((r) => r.src || "");
  const allSelected = rows.length > 0 && rows.every((r) => pickKey(r.src) && selected.has(pickKey(r.src)));

  const togglePick = (src: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(src)) next.delete(src);
      else next.add(src);
      return next;
    });
  };

  const toggleAll = () => {
    setSelected(allSelected ? new Set() : new Set(rows.map((r) => pickKey(r.src)).filter(Boolean)));
  };

  const run = async () => {
    setBusy(true);
    try {
      // 左栏选中某个文件夹时只整理该目录（服务端校验范围并只处理其下文件），
      // 未选文件夹才表示整个待整理目录。
      await post("/api/organize/run", folder ? { folder } : {});
      useUi.getState().toastOk("已开始整理，进度见任务条");
      void loadPending();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const ingest = async (row: OrganizeRow, target?: string): Promise<boolean> => {
    if (!row.src || !(target || row.dst)) return false;
    const key = pickKey(row.src);
    if (ingestLock.current.has(key)) return false;
    ingestLock.current.add(key);
    setIngesting(new Set(ingestLock.current));
    try {
      const r = await post<OrganizeOutcomeReply>("/api/organize/one", {
        src: row.src,
        dst: target || row.dst,
      });
      const status = r.status || "placed";
      const ui = useUi.getState();
      const note = trOrganizeNote(r);
      if (status === "placed") {
        const warn = trResponseWarning(r, "ledger");
        if (warn) ui.toastWarn(t("ui.pending.file_is_in_place_but", { warn }));
        else ui.toastOk(t("ui.pending.one_track_added_to_library"));
      } else if (status === "skipped") {
        ui.toastWarn(note || t("ui.common.skipped_this_track_file_was"));
      } else if (status === "failed") {
        ui.toastErr(note || t("ui.pending.import_failed"));
      } else {
        ui.toastWarn(note || t("ui.pending.ingest_result_unclear_please_check"));
      }
      void loadPending();
      return status !== "failed";
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
      return false;
    } finally {
      ingestLock.current.delete(key);
      setIngesting(new Set(ingestLock.current));
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{t("ui.common.pending_files")}</h2>
          <p className="muted">
            {pendingError
              ? trText(pendingError)
              : pending
                ? truncated
                  ? t("ui.pending.tracks_in_inbox_previewing_first", {
                      total: inboxTotal,
                      shown: previewShown,
                      ready: summary.ready ?? 0,
                      conflicts: summary.conflicts ?? 0,
                      uncertain: summary.uncertain ?? 0,
                    })
                  : t("ui.pending.tracks_ready_conflicts_confirm", {
                      total: inboxTotal,
                      ready: summary.ready ?? 0,
                      conflicts: summary.conflicts ?? 0,
                      uncertain: summary.uncertain ?? 0,
                    })
                : t(pendingLoading ? "ui.common.reading_inbox_folders" : "ui.common.no_preview_results_yet")}
          </p>
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <>
              <button className="btn ghost" disabled={!rows.length} onClick={toggleAll}>
                {t(allSelected ? "ui.common.deselect_all" : "ui.common.select_all")}
              </button>
              <button className="btn ghost" disabled={!selectedSrcs.length} onClick={() => setTagBatch(true)}>
                {selectedSrcs.length ? t("ui.pending.batch_edit_tags", { n: selectedSrcs.length }) : t("ui.common.batch_edit_tags")}
              </button>
              <button className="btn primary" disabled={busy || !rows.length} onClick={() => void run()}>
                {t("ui.common.start_organizing")}</button>
            </>
          ) : null}
          <button className="btn ghost" onClick={() => void loadPending()}>
            {t("ui.common.preview_organize")}</button>
        </div>
      </header>

      {folder ? (
        <div className="toolbar">
          <span className="muted ellipsis" title={folder}>
            {folder}
          </span>
          <span className="spacer" />
          <button className="btn tiny" onClick={() => setFolder("")}>
            {t("ui.common.show_all")}</button>
        </div>
      ) : null}

      {truncated ? (
        <p className="muted">
          {t("ui.pending.preview_lists_only_first_tracks", { shown: previewShown, total: inboxTotal })}
        </p>
      ) : null}

      {pending?.warnings?.length ? (
        <ul className="hints">
          {pending.warnings.map((w, i) => (
            <li key={i} className="muted">
              {trText(w)}
            </li>
          ))}
        </ul>
      ) : null}

      {!pendingError && pending && !rows.length ? <Empty title={t("ui.common.no_intake_ready_tracks_in")} hint={t("ui.pending.drop_new_songs_into_staging")} /> : null}

      {rows.length ? (
        <div className="rows">
          {rows.map((row, i) => {
            const src = (row.src || "").replace(/\\/g, "/");
            const readMismatch = row.read_error_code === "format_mismatch";
            const readFailed = row.read_error_code === "read_failed";
            const ingestBlocked = row.blocked
              ? readMismatch
                ? t("ui.pending.file_extension_does_not_match")
                : readFailed
                  ? t("ui.pending.audio_file_could_not_be")
                  : t("ui.pending.this_track_is_missing_tags")
              : row.conflict
                ? t("ui.pending.this_track_has_same_conflict")
                : "";
            return (
              <div key={`${row.src}-${i}`} className="row">
                <div className="row-main">
                  <label className="row-title">
                    <input
                      type="checkbox"
                      checked={selected.has(src)}
                      onChange={() => togglePick(src)}
                      aria-label={t("ui.common.select", { name: row.title || src.split("/").pop() || "—" })}
                    />
                    <strong className="ellipsis">{row.title || src.split("/").pop() || t("ui.pending.unrecognized")}</strong>
                  </label>
                  <span className="muted ellipsis" title={row.dst}>
                    {row.artist || t("ui.common.unknown_artist")} · {row.album || t("ui.pending.unrecognized_album")}
                  </span>
                  <span className="muted ellipsis">{row.dst || (readMismatch || readFailed ? t("ui.pending.target_path_cannot_be_computed") : t("ui.pending.cannot_compute_target_path_fill"))}</span>
                </div>
                <div className="row-tags">
                  {row.conflict ? <Badge kind="bad">{t("ui.pending.conflict", { conflict: row.conflict })}</Badge> : null}
                  {readMismatch ? <Badge kind="bad">{t("ui.pending.extension_does_not_match_actual")}</Badge> : readFailed ? <Badge kind="bad">{t("ui.common.read_failed")}</Badge> : null}
                  {row.blocked ? <Badge kind="bad">{t("ui.common.cannot_intake")}</Badge> : null}
                  {row.warn ? <Badge kind="warn">{t("ui.common.needs_confirmation")}</Badge> : null}
                  {(row.lyric || row.cover) ? <Badge kind="info">{t("ui.common.with_companion_files")}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      <button
                        className="btn tiny ghost"
                        onClick={() => setTagRow(row)}
                        title={t("ui.pending.edit_title_artist_album_before")}
                      >
                        {t("ui.common.edit_tags_2")}</button>
                      <button
                        className="btn tiny"
                        disabled={!row.dst}
                        onClick={() => {
                          setEditing(row);
                          setDst(row.dst || "");
                        }}
                      >
                        {t("ui.common.change_path")}</button>
                      <button
                        className="btn tiny primary"
                        disabled={!row.src || !row.dst || !!ingestBlocked || ingesting.has(src)}
                        title={ingestBlocked || undefined}
                        onClick={() => void ingest(row)}
                      >
                        {t("ui.common.ingest")}</button>
                    </>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      ) : null}

      {editing ? (
        <Modal
          title={t("ui.common.intake_target_path")}
          subtitle={editing.src || ""}
          onClose={() => setEditing(null)}
          footer={
            <>
              <button className="btn ghost" onClick={() => setEditing(null)}>
                {t("ui.common.cancel")}</button>
              <button
                className="btn primary"
                disabled={!!editing && ingesting.has(pickKey(editing.src))}
                onClick={() => {
                  const row = editing;
                  void ingest(row, dst).then((ok) => {
                    if (ok) setEditing((cur) => (cur === row ? null : cur));
                  });
                }}
              >
                {t("ui.common.intake_to_this_path")}</button>
            </>
          }
        >
          <input className="input mono" value={dst} onChange={(e) => setDst(e.target.value)} />
          <p className="muted">{t("ui.pending.target_must_be_inside_music")}</p>
        </Modal>
      ) : null}

      {tagRow ? (
        <TagEditorModal
          mode="single"
          src={tagRow.src}
          subtitle={tagRow.title || tagRow.src}
          initial={{
            title: tagRow.title,
            artist: tagRow.artist,
            album_artist: tagRow.album_artist,
            album: tagRow.album,
            year: tagRow.year,
            track: tagRow.track,
            disc: tagRow.disc,
          }}
          onClose={() => setTagRow(null)}
          onSaved={() => void loadPending()}
        />
      ) : null}

      {tagBatch ? (
        <TagEditorModal
          mode="batch"
          srcs={selectedSrcs}
          subtitle={t("ui.pending.blank_fields_stay_unchanged_batch")}
          onClose={() => setTagBatch(false)}
          onSaved={() => {
            setSelected(new Set());
            void loadPending();
          }}
        />
      ) : null}
    </section>
  );
}
