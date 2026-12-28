/**
 * 最近入库：看自动整理落位到了哪里，确认无误、就地改路径、或整条撤销。
 *
 * 所有动作都只动账本和那一首文件；撤销会把文件搬回原处并清空专辑目录，
 * 因此危险动作（撤销 / 忽略）都二次确认。
 */
import { useState } from "react";
import { errorKind, post } from "../api/client";
import { Badge, Empty, Modal } from "../components";
import { intakeItemKey, useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import type { IntakeItem, OrganizeOutcomeReply } from "../api/types";
import TagEditorModal from "./shared/TagEditorModal";
import { t, trOrganizeNote, trText } from "../i18n";

/**
 * 服务端标了 kind=transient 的失败是「重试即可」的那一类（租约被占、I/O 抖动、
 * 可续作的部分状态），补一句提示，避免和需要人工核对的失败混在一起。
 * 未登记分类的旧错误码没有 kind，保持原来的文案。
 */
function withRetryHint(msg: string, e: unknown): string {
  return errorKind(e) === "transient" ? msg + t("ui.common.retry_in_moment") : msg;
}

export default function IntakeView() {
  const viewer = useAuth((s) => s.viewer);
  const { intake, intakeScope, intakeError, intakeLoading, loadIntake, loadMoreIntake } = useTools();
  const [moving, setMoving] = useState<IntakeItem | null>(null);
  const [tagging, setTagging] = useState<IntakeItem | null>(null);
  const [dst, setDst] = useState("");
  const [busy, setBusy] = useState("");

  const items = intake?.items || [];
  const total = intake?.total ?? items.length;

  const more = async () => {
    try {
      await loadMoreIntake();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  const act = async (key: string, path: string, body: Record<string, unknown>, ok: string) => {
    setBusy(key);
    try {
      await post(path, body);
      useUi.getState().toastOk(ok);
      await loadIntake();
    } catch (e) {
      useUi.getState().toastErr(withRetryHint((e as Error).message, e));
    } finally {
      setBusy("");
    }
  };

  // 撤销：旧账本（无 size/mtime）先显示“可确认撤销”，用户二次确认后带 confirm
  // 重发；返回的备注（例如源歌词还在导致库内 .lrc 未退回）必须直接展示给用户。
  const revert = async (it: IntakeItem, confirmed = false) => {
    const key = String(it.id || "");
    if (!key) return;
    setBusy(key);
    try {
      const r = await post<OrganizeOutcomeReply & { sidecars_kept?: number; sidecars_moved?: number }>("/api/intake/revert", { id: it.id, confirm: confirmed });
      const ui = useUi.getState();
      const note = trOrganizeNote({ status: "ok", note: r.note || "已撤销", note_parts: r.note_parts });
      if ((r.sidecars_kept ?? 0) > 0) ui.toastWarn(note || t("ui.intake.undone"));
      else ui.toastOk(note || t("ui.intake.undone"));
      await loadIntake();
    } catch (e) {
      const err = e as Error & { code?: string; params?: Record<string, unknown> };
      if (!confirmed && err.code === "revert_needs_confirm" && err.params?.confirmable === true) {
        if (!window.confirm(t("ui.common.this_intake_record_is_from"))) {
          return;
        }
        await revert(it, true);
        return;
      }
      useUi.getState().toastErr(withRetryHint(err.message || t("ui.intake.revert_failed"), e));
    } finally {
      setBusy("");
    }
  };

  // 改路径未落位时服务端返回 200 + status/note（没有 ok），不能当成功提示；
  // 未落位保留弹窗，方便用户按原因改目标路径后重试。
  const move = async (it: IntakeItem) => {
    const key = String(it.id || "");
    if (!key) return;
    setBusy(key);
    try {
      const r = await post<OrganizeOutcomeReply>("/api/intake/move", { id: it.id, dst });
      const ui = useUi.getState();
      const note = trOrganizeNote(r);
      if (r.ok) {
        if (r.old_source_kept === true) ui.toastWarn(note || t("ui.intake.old_file_is_still_there"));
        else ui.toastOk(note || t("ui.intake.moved_to_new_path"));
        setMoving(null);
        await loadIntake();
        return;
      }
      if (r.status === "skipped") {
        ui.toastWarn(note || t("ui.common.skipped_this_track_file_was"));
      } else if (r.status === "failed") {
        ui.toastErr(note || t("ui.intake.move_failed"));
      } else {
        ui.toastWarn(note || t("ui.intake.move_result_unclear_refresh_list"));
      }
      await loadIntake();
    } catch (e) {
      useUi.getState().toastErr(withRetryHint((e as Error).message || t("ui.intake.move_failed"), e));
    } finally {
      setBusy("");
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{t(intakeScope === "confirmed" ? "ui.intake.intake_confirmed" : "ui.intake.recently_added")}</h2>
          <p className="muted">
            {intakeError
              ? trText(intakeError)
              : total > items.length
                ? `${t("ui.intake.showing_of", { shown: items.length, total })} · ${t("ui.intake.records_pending_confirmed", { items: items.length, queue: intake?.queue ?? 0, confirmed: intake?.confirmed ?? 0 })}`
                : t("ui.intake.records_pending_confirmed", { items: items.length, queue: intake?.queue ?? 0, confirmed: intake?.confirmed ?? 0 })}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" onClick={() => void loadIntake()}>
            {t("ui.common.refresh")}</button>
        </div>
      </header>

      {!intakeError && !items.length ? (
        <Empty title={t(intakeLoading ? "ui.intake.loading_ledger" : intakeScope === "confirmed" ? "ui.intake.no_confirmed_intakes_yet" : "ui.intake.no_intakes_awaiting_confirmation")} />
      ) : null}

      {items.length ? (
        <div className="rows">
          {items.map((it, i) => {
            const key = intakeItemKey(it) || String(i);
            // 后端只返回 review（"ok" = 已人工确认，空 = 待确认），没有 marked 字段。
            const marked = it.review === "ok";
            const pathLocked = Boolean(it.path_locked);
            const recovered =
              it.status === "unknown" ||
              (it.note || "").startsWith("上次整理中断") ||
              (Array.isArray(it.note_parts) &&
                it.note_parts.some(
                  (p) => p.code === "intake_note_organize_recovered" || p.code === "intake_note_organize_recovered_uncertain",
                ));
            return (
              <div key={key} className={recovered && !marked ? "row row-recovered" : "row"}>
                <div className="row-main">
                  <strong className="ellipsis">{it.title || (it.path || "").split(/[\\/]/).pop() || t("ui.common.untitled")}</strong>
                  <span className="muted ellipsis">{it.artist || t("ui.common.unknown_artist")}{it.album ? ` · ${it.album}` : ""}</span>
                  <span className="muted ellipsis mono">{it.path || it.dst || ""}</span>
                </div>
                <div className="row-tags">
                  {it.size_unknown ? <Badge kind="info">{t("ui.intake.size_unknown")}</Badge> : null}
                  {recovered && !marked ? <Badge kind="warn">{t("ui.intake.interrupted_verify")}</Badge> : null}
                  {marked ? <Badge kind="ok">{t("ui.common.confirmed")}</Badge> : recovered ? null : <Badge kind="warn">{t("ui.common.pending_confirmation")}</Badge>}
                  {it.status && !(recovered && !marked) ? <Badge kind="info">{trText(it.status)}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      {!pathLocked ? (
                        <button className="btn tiny ghost" disabled={!it.path} onClick={() => setTagging(it)} title={t("ui.intake.edit_this_track_title_artist")}>
                          {t("ui.common.edit_tags_2")}</button>
                      ) : null}
                      <button
                        className="btn tiny"
                        disabled={!it.id || busy === key}
                        onClick={() =>
                          void act(key, "/api/intake/mark", { id: it.id, review: marked ? "" : "ok" }, marked ? "已取消确认" : "已确认无误")
                        }
                      >
                        {t(marked ? "ui.intake.unconfirm" : "ui.intake.looks_right")}
                      </button>
                      {!pathLocked ? (
                        <>
                          <button
                            className="btn tiny"
                            disabled={!it.id || busy === key}
                            onClick={() => {
                              setMoving(it);
                              setDst(it.path || it.dst || "");
                            }}
                          >
                            {t("ui.common.change_path")}</button>
                          <button
                            className="btn tiny"
                            disabled={!it.id || busy === key}
                            onClick={() => {
                              const confirmText = it.size_unknown
                                ? t("ui.common.this_intake_record_is_from")
                                : t("ui.intake.undo_this_intake_files_will");
                              if (!window.confirm(confirmText)) return;
                              void revert(it, Boolean(it.size_unknown));
                            }}
                          >
                            {t(it.size_unknown ? "ui.intake.confirm_undo" : "ui.common.undo")}</button>
                        </>
                      ) : null}
                      {/* 忽略：把记录从待确认列表里划掉，不搬文件 */}
                      <button
                        className="btn tiny ghost"
                        disabled={!it.id || busy === key}
                        onClick={() => {
                          if (!window.confirm(t("ui.intake.ignore_this_intake_record_files"))) return;
                          void act(key, "/api/intake/forget", { id: it.id }, "已忽略这条记录");
                        }}
                      >
                        {t("ui.intake.ignore")}</button>
                    </>
                  ) : null}
                </div>
              </div>
            );
          })}
          {intake?.has_more ? (
            <div className="pane-actions">
              <button className="btn tiny" disabled={intakeLoading} onClick={() => void more()}>
                {t("ui.intake.load_more_remaining", { n: Math.max(0, total - items.length) })}
              </button>
            </div>
          ) : null}
        </div>
      ) : null}

      {tagging ? (
        <TagEditorModal
          mode="single"
          src={tagging.path}
          subtitle={tagging.path}
          initial={{ title: tagging.title, artist: tagging.artist, album: tagging.album }}
          onClose={() => setTagging(null)}
          onSaved={() => void loadIntake()}
        />
      ) : null}

      {moving ? (
        <Modal
          title={t("ui.intake.change_target_path")}
          subtitle={moving.path || ""}
          onClose={() => setMoving(null)}
          footer={
            <>
              <button className="btn ghost" onClick={() => setMoving(null)}>
                {t("ui.common.cancel")}</button>
              <button
                className="btn primary"
                disabled={!moving.id || busy === String(moving.id)}
                onClick={() => void move(moving)}
              >
                {t("ui.common.move")}</button>
            </>
          }
        >
          <input className="input mono" value={dst} onChange={(e) => setDst(e.target.value)} />
          <p className="muted">{t("ui.intake.target_must_be_inside_music")}</p>
        </Modal>
      ) : null}
    </section>
  );
}
