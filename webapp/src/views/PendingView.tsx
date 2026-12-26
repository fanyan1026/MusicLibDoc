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
import { t as __t, trOrganizeNote, trResponseWarning } from "../i18n";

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
      await post("/api/organize/run", {});
      useUi.getState().toastOk("已开始整理，进度见任务条");
      void loadPending();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const ingest = async (row: OrganizeRow, target?: string) => {
    if (!row.src || !(target || row.dst)) return;
    const key = pickKey(row.src);
    if (ingestLock.current.has(key)) return;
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
        if (warn) ui.toastWarn(__t("文件已落位，但{warn}", { warn }));
        else ui.toastOk(__t("已入库一首"));
      } else if (status === "skipped") {
        ui.toastWarn(note || __t("这首已跳过，文件未移动"));
      } else if (status === "failed") {
        ui.toastErr(note || __t("入库失败"));
      } else {
        ui.toastWarn(note || __t("入库结果不明，请人工确认"));
      }
      void loadPending();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      ingestLock.current.delete(key);
      setIngesting(new Set(ingestLock.current));
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t("待整理项")}</h2>
          <p className="muted">
            {__t(
              pendingError
                ? pendingError
                : pending
                  ? truncated
                    ? __t(
                        "待整理目录共 {total} 首，当前仅预览前 {shown} 首 · 可直接入库 {ready} · 冲突 {conflicts} · 需确认 {uncertain}",
                        { total: inboxTotal, shown: previewShown, ready: summary.ready ?? 0, conflicts: summary.conflicts ?? 0, uncertain: summary.uncertain ?? 0 },
                      )
                    : `共 ${inboxTotal} 首 · 可直接入库 ${summary.ready ?? 0} · 冲突 ${summary.conflicts ?? 0} · 需确认 ${summary.uncertain ?? 0}`
                  : pendingLoading
                    ? "正在读取待整理目录…"
                    : "还没有预览结果",
            )}
          </p>
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <>
              <button className="btn ghost" disabled={!rows.length} onClick={toggleAll}>
                {__t(allSelected ? "取消全选" : "全选")}
              </button>
              <button className="btn ghost" disabled={!selectedSrcs.length} onClick={() => setTagBatch(true)}>
                {__t(selectedSrcs.length ? `批量改标签（${selectedSrcs.length}）` : "批量改标签")}
              </button>
              <button className="btn primary" disabled={busy || !rows.length} onClick={() => void run()}>
                {__t("开始整理")}</button>
            </>
          ) : null}
          <button className="btn ghost" onClick={() => void loadPending()}>
            {__t("预览整理")}</button>
        </div>
      </header>

      {folder ? (
        <div className="toolbar">
          <span className="muted ellipsis" title={folder}>
            {folder}
          </span>
          <span className="spacer" />
          <button className="btn tiny" onClick={() => setFolder("")}>
            {__t("显示全部")}</button>
        </div>
      ) : null}

      {truncated ? (
        <p className="muted">
          {__t("预览只列出前 {shown} 首，点「开始整理」仍会处理待整理目录里的全部 {total} 首。", { shown: previewShown, total: inboxTotal })}
        </p>
      ) : null}

      {pending?.warnings?.length ? (
        <ul className="hints">
          {pending.warnings.map((w, i) => (
            <li key={i} className="muted">
              {__t(w)}
            </li>
          ))}
        </ul>
      ) : null}

      {!pendingError && pending && !rows.length ? <Empty title={__t("待整理目录里没有可入库的曲目")} hint={__t("把新歌丢进待整理目录后点「预览整理」。")} /> : null}

      {rows.length ? (
        <div className="rows">
          {rows.map((row, i) => {
            const src = (row.src || "").replace(/\\/g, "/");
            const readMismatch = row.read_error_code === "format_mismatch";
            const readFailed = row.read_error_code === "read_failed";
            const ingestBlocked = row.blocked
              ? readMismatch
                ? __t("疑似扩展名与实际格式不符，无法入库；请检查文件扩展名或换一份正确的文件")
                : readFailed
                  ? __t("音频读取失败，无法入库；请检查文件是否损坏或权限不足")
                  : __t("这首缺少标签，先改标签并重新预览后再入库")
              : row.conflict
                ? __t("这首有同名冲突，请用「开始整理」按覆盖策略处理，或改路径后再入库")
                : "";
            return (
              <div key={`${row.src}-${i}`} className="row">
                <div className="row-main">
                  <label className="row-title">
                    <input
                      type="checkbox"
                      checked={selected.has(src)}
                      onChange={() => togglePick(src)}
                      aria-label={__t("选择 {name}", { name: row.title || src.split("/").pop() || "—" })}
                    />
                    <strong className="ellipsis">{row.title || src.split("/").pop() || __t("未识别")}</strong>
                  </label>
                  <span className="muted ellipsis" title={row.dst}>
                    {row.artist || __t("未知歌手")} · {row.album || __t("未识别专辑")}
                  </span>
                  <span className="muted ellipsis">{row.dst || (readMismatch || readFailed ? __t("目标路径算不出来，请先解决文件读取或格式问题") : __t("目标路径算不出来，需要先补标签"))}</span>
                </div>
                <div className="row-tags">
                  {row.conflict ? <Badge kind="bad">{__t("冲突：{conflict}", { conflict: row.conflict })}</Badge> : null}
                  {readMismatch ? <Badge kind="bad">{__t("疑似扩展名与实际格式不符")}</Badge> : readFailed ? <Badge kind="bad">{__t("读取失败")}</Badge> : null}
                  {row.blocked ? <Badge kind="bad">{__t("不可入库")}</Badge> : null}
                  {row.warn ? <Badge kind="warn">{__t("需确认")}</Badge> : null}
                  {(row.lyric || row.cover) ? <Badge kind="info">{__t("带随行文件")}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      <button
                        className="btn tiny ghost"
                        onClick={() => setTagRow(row)}
                        title={__t("入库前改标题 / 歌手 / 专辑等标签，改完重新预览会重算目标路径")}
                      >
                        {__t("改标签")}</button>
                      <button
                        className="btn tiny"
                        disabled={!row.dst}
                        onClick={() => {
                          setEditing(row);
                          setDst(row.dst || "");
                        }}
                      >
                        {__t("改路径")}</button>
                      <button
                        className="btn tiny primary"
                        disabled={!row.src || !row.dst || !!ingestBlocked || ingesting.has(src)}
                        title={ingestBlocked || undefined}
                        onClick={() => void ingest(row)}
                      >
                        {__t("入库")}</button>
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
          title={__t("入库目标路径")}
          subtitle={editing.src || ""}
          onClose={() => setEditing(null)}
          footer={
            <>
              <button className="btn ghost" onClick={() => setEditing(null)}>
                {__t("取消")}</button>
              <button
                className="btn primary"
                disabled={!!editing && ingesting.has(pickKey(editing.src))}
                onClick={() => {
                  void ingest(editing, dst);
                  setEditing(null);
                }}
              >
                {__t("按这个路径入库")}</button>
            </>
          }
        >
          <input className="input mono" value={dst} onChange={(e) => setDst(e.target.value)} />
          <p className="muted">{__t("目标必须在音乐库目录内，扩展名不能改；服务端会再校验一次。")}</p>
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
          subtitle={__t("留空的项目不会修改；批量只写公共字段")}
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
