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
import { t, t as __t, trOrganizeNote } from "../i18n";

/**
 * 服务端标了 kind=transient 的失败是「重试即可」的那一类（租约被占、I/O 抖动、
 * 可续作的部分状态），补一句提示，避免和需要人工核对的失败混在一起。
 * 未登记分类的旧错误码没有 kind，保持原来的文案。
 */
function withRetryHint(msg: string, e: unknown): string {
  return errorKind(e) === "transient" ? msg + __t("，稍后可重试") : msg;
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
      if ((r.sidecars_kept ?? 0) > 0) ui.toastWarn(note || __t("已撤销"));
      else ui.toastOk(note || __t("已撤销"));
      await loadIntake();
    } catch (e) {
      const err = e as Error & { code?: string; params?: Record<string, unknown> };
      if (!confirmed && err.code === "revert_needs_confirm" && err.params?.confirmable === true) {
        if (!window.confirm(t("这条入库记录来自旧账本，缺少文件大小和修改时间，无法自动校验。确认仍要把文件搬回原处吗？"))) {
          return;
        }
        await revert(it, true);
        return;
      }
      useUi.getState().toastErr(withRetryHint(err.message || __t("撤销失败"), e));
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
        if (r.old_source_kept === true) ui.toastWarn(note || __t("旧位置文件仍在，请手动删除"));
        else ui.toastOk(note || __t("已移动到新路径"));
        setMoving(null);
        await loadIntake();
        return;
      }
      if (r.status === "skipped") {
        ui.toastWarn(note || __t("这首已跳过，文件未移动"));
      } else if (r.status === "failed") {
        ui.toastErr(note || __t("移动失败"));
      } else {
        ui.toastWarn(note || __t("移动结果不明，请刷新列表核对"));
      }
      await loadIntake();
    } catch (e) {
      useUi.getState().toastErr(withRetryHint((e as Error).message || __t("移动失败"), e));
    } finally {
      setBusy("");
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t(intakeScope === "confirmed" ? "已确认入库" : "最近入库")}</h2>
          <p className="muted">
            {intakeError
              ? __t(intakeError)
              : total > items.length
                ? `${__t("已显示 {shown} / 共 {total} 条", { shown: items.length, total })} · ${__t(
                    `${items.length} 条 · 待确认 ${intake?.queue ?? 0} · 已确认 ${intake?.confirmed ?? 0}`,
                  )}`
                : __t(`${items.length} 条 · 待确认 ${intake?.queue ?? 0} · 已确认 ${intake?.confirmed ?? 0}`)}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" onClick={() => void loadIntake()}>
            {__t("刷新")}</button>
        </div>
      </header>

      {!intakeError && !items.length ? (
        <Empty title={__t(intakeLoading ? "正在读取账本…" : intakeScope === "confirmed" ? "还没有确认过的入库" : "没有待确认的入库")} />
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
                  <strong className="ellipsis">{it.title || (it.path || "").split(/[\\/]/).pop() || __t("未命名")}</strong>
                  <span className="muted ellipsis">{it.artist || __t("未知歌手")}{it.album ? ` · ${it.album}` : ""}</span>
                  <span className="muted ellipsis mono">{it.path || it.dst || ""}</span>
                </div>
                <div className="row-tags">
                  {it.size_unknown ? <Badge kind="info">{__t("大小未知")}</Badge> : null}
                  {recovered && !marked ? <Badge kind="warn">{__t("中断恢复待核对")}</Badge> : null}
                  {marked ? <Badge kind="ok">{__t("已确认")}</Badge> : recovered ? null : <Badge kind="warn">{__t("待确认")}</Badge>}
                  {it.status && !(recovered && !marked) ? <Badge kind="info">{__t(it.status)}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      {!pathLocked ? (
                        <button className="btn tiny ghost" disabled={!it.path} onClick={() => setTagging(it)} title={__t("改这一首的标题 / 歌手 / 专辑等标签")}>
                          {__t("改标签")}</button>
                      ) : null}
                      <button
                        className="btn tiny"
                        disabled={!it.id || busy === key}
                        onClick={() =>
                          void act(key, "/api/intake/mark", { id: it.id, review: marked ? "" : "ok" }, marked ? "已取消确认" : "已确认无误")
                        }
                      >
                        {__t(marked ? "取消确认" : "确认无误")}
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
                            {__t("改路径")}</button>
                          <button
                            className="btn tiny"
                            disabled={!it.id || busy === key}
                            onClick={() => {
                              const confirmText = it.size_unknown
                                ? t("这条入库记录来自旧账本，缺少文件大小和修改时间，无法自动校验。确认仍要把文件搬回原处吗？")
                                : t("撤销这条入库：文件会搬回原处。继续？");
                              if (!window.confirm(confirmText)) return;
                              void revert(it, Boolean(it.size_unknown));
                            }}
                          >
                            {__t(it.size_unknown ? "确认撤销" : "撤销")}</button>
                        </>
                      ) : null}
                      {/* 忽略：把记录从待确认列表里划掉，不搬文件 */}
                      <button
                        className="btn tiny ghost"
                        disabled={!it.id || busy === key}
                        onClick={() => {
                          if (!window.confirm(t("忽略这条入库记录？不会搬动文件，只是不再出现在待确认里。"))) return;
                          void act(key, "/api/intake/forget", { id: it.id }, "已忽略这条记录");
                        }}
                      >
                        {__t("忽略")}</button>
                    </>
                  ) : null}
                </div>
              </div>
            );
          })}
          {intake?.has_more ? (
            <div className="pane-actions">
              <button className="btn tiny" disabled={intakeLoading} onClick={() => void more()}>
                {__t("加载更多（还有 {n} 条）", { n: Math.max(0, total - items.length) })}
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
          title={__t("改入新路径")}
          subtitle={moving.path || ""}
          onClose={() => setMoving(null)}
          footer={
            <>
              <button className="btn ghost" onClick={() => setMoving(null)}>
                {__t("取消")}</button>
              <button
                className="btn primary"
                disabled={!moving.id || busy === String(moving.id)}
                onClick={() => void move(moving)}
              >
                {__t("移动")}</button>
            </>
          }
        >
          <input className="input mono" value={dst} onChange={(e) => setDst(e.target.value)} />
          <p className="muted">{__t("只能移到音乐库目录内，且不能覆盖已有文件；同名歌词会一起搬。")}</p>
        </Modal>
      ) : null}
    </section>
  );
}
