/** 歌词编辑器：整段原文编辑 + 偏移微调，保存前跑一次 dry_run 看会写几行。 */
import { useCallback, useEffect, useState } from "react";
import { get, post } from "../../api/client";
import { Modal, useAsync } from "../../components";
import { useUi } from "../../stores/ui";
import type { Track } from "../../api/types";
import { n, s, type Row } from "./common";
import { t as __t } from "../../i18n";

export function LyricEditor({ track, onClose, onSaved }: { track: Track; onClose: () => void; onSaved: () => void }) {
  const rec = track as unknown as Row;
  const { data, error, reload: reloadSummary } = useAsync<Row>(() => get(`/api/lyrics?track=${encodeURIComponent(track.id)}`), [track.id]);
  const [text, setText] = useState<string | null>(null);
  // 磁盘基线：用于判断文本框是否改过。应用偏移会直接改写磁盘并用磁盘内容覆盖编辑框，
  // 有未保存修改时必须先确认，否则用户刚改的内容会无提示丢失。
  const [diskText, setDiskText] = useState<string | null>(null);
  const [offset, setOffset] = useState(0);
  const [preview, setPreview] = useState("");
  const [busy, setBusy] = useState("");
  const [scan, setScan] = useState<Row | null>(null);
  const [loadErr, setLoadErr] = useState("");
  const [find, setFind] = useState("");
  const [repl, setRepl] = useState("");

  // 编辑内容只认 /api/lrc/edit 返回的完整 text：/api/lyrics 的 raw 是给预览用的
  // 截断版（前 3000 字），拿它回写会把长歌词（双语等）静默截断。
  const raw = text ?? "";
  const loaded = text !== null;
  const dirty = diskText !== null && raw !== diskText;
  const range = (data?.offset_range as Row) || {};
  const min = n(range.min_ms ?? -3600000);
  const max = n(range.max_ms ?? 3600000);

  const loadFull = useCallback(() => {
    setLoadErr("");
    return get<Row>(`/api/lrc/edit?track_id=${encodeURIComponent(track.id)}`)
      .then((d) => {
        setScan(d);
        const t = s(d.text);
        setText(t);
        setDiskText(t);
        return true;
      })
      .catch((e) => {
        // 偏移成功后重载失败时，旧正文已经落后于磁盘；清空并让 loaded=false，
        // 保存/预检会随按钮禁用，避免把旧时间轴写回覆盖刚应用的偏移。
        setText(null);
        setDiskText(null);
        setLoadErr((e as Error).message);
        return false;
      });
  }, [track.id]);

  // /api/lrc/edit 是编辑辅助：返回完整正文 + 总行数与乱码行（U+FFFD）样本。
  useEffect(() => {
    setText(null);
    setPreview("");
    setOffset(0);
    void loadFull();
  }, [loadFull]);

  // 关闭/ESC/点遮罩都要先确认未保存修改，避免刚编辑的正文无提示丢失。
  const requestClose = useCallback(() => {
    if (dirty && !window.confirm(__t("当前有未保存的修改，确定放弃并关闭？"))) return;
    onClose();
  }, [dirty, onClose]);

  const reloadFromDisk = () => {
    if (dirty && !window.confirm(__t("当前有未保存的修改，从磁盘重新载入将丢弃这些修改，继续？"))) return;
    void loadFull().then((ok) => {
      if (ok) useUi.getState().toastOk("已从磁盘重新载入完整歌词");
      else useUi.getState().toastErr("重新载入失败，请看上方错误提示");
    });
  };

  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [dirty]);

  /** 查找替换只改本地文本框，仍然要「保存到 .lrc」才落盘，可先「预检」。 */
  const applyReplace = () => {
    if (!loaded) {
      useUi.getState().toastWarn("歌词还没载入完成，稍后再试");
      return;
    }
    if (!find) {
      useUi.getState().toastWarn("先填要查找的内容");
      return;
    }
    const next = raw.split(find).join(repl);
    if (next === raw) {
      useUi.getState().toastWarn("没有找到匹配内容");
      return;
    }
    setText(next);
    useUi.getState().toastOk("已替换，确认无误后点「保存到 .lrc」");
  };

  const save = async (dry: boolean) => {
    if (!loaded) {
      useUi.getState().toastWarn("歌词还没载入完成，不能保存");
      return;
    }
    setBusy(dry ? "dry" : "save");
    try {
      const res = await post<Row>("/api/lrc/save", { id: track.id, text: raw, dry_run: dry });
      if (dry) setPreview(s(res.message) || "预检通过");
      else {
        useUi.getState().toastOk(s(res.message) || "歌词已保存");
        onSaved();
        onClose();
      }
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const applyOffset = async () => {
    if (!loaded) {
      useUi.getState().toastWarn("歌词还没载入完成，稍后再试");
      return;
    }
    if (offset === 0) {
      useUi.getState().toastWarn(__t("偏移量为 0，未做修改"));
      return;
    }
    if (dirty) {
      if (!window.confirm(__t("当前有未保存的修改。应用偏移会重新载入磁盘歌词，这些修改将被丢弃，继续？"))) return;
    }
    setBusy("offset");
    try {
      await post("/api/lrc/offset", { id: track.id, offset_ms: offset });
      // 偏移已直接改写磁盘 .lrc：必须把编辑框和可调区间都同步成新状态，
      // 否则接着点「保存到 .lrc」会用旧时间轴覆盖偏移，输入框的上下限也会过期。
      reloadSummary();
      const reloaded = await loadFull();
      setOffset(0);
      setPreview("");
      const sign = offset > 0 ? "+" : "";
      const delta = `${sign}${offset} ms`;
      if (reloaded) useUi.getState().toastOk(__t("已整体偏移 {sign}{offset} ms", { sign, offset }));
      else
        useUi.getState().toastWarn(
          __t("已整体偏移 {delta}，但重新载入失败，请点「从磁盘重新载入」重试", { delta }),
        );
      onSaved();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <Modal
      title={__t("歌词编辑")}
      subtitle={`${track.title || track.name} · ${track.artist || ""}`}
      onClose={requestClose}
      footer={
        <>
          <button className="btn ghost" disabled={busy === "dry" || !loaded} onClick={() => void save(true)}>
            {__t("预检")}</button>
          <button className="btn primary" disabled={busy === "save" || !loaded} onClick={() => void save(false)}>
            {__t("保存到 .lrc")}</button>
        </>
      }
    >
      {error ? <p className="error">{__t(error)}</p> : null}
      {loadErr ? <p className="error">{__t(`读取完整歌词失败：${loadErr}（请点「从磁盘重新载入」重试）`)}</p> : null}
      {preview ? <p className="muted">{__t(preview)}</p> : null}
      <p className="muted">
        {rec.lrc_path ? <>{__t("文件：")}{s(rec.lrc_path)}</> : __t("还没有 .lrc，保存会新建文件")}
        {__t(data?.encoding ? ` · 编码 ${s(data.encoding)}` : "")}
        {__t(scan?.stats ? ` · 共 ${n((scan.stats as Row).lines)} 行` : "")}
      </p>
      {(() => {
        const stats = (scan?.stats as Row) || {};
        const bad = n(stats.bad_lines);
        const samples = (stats.bad_samples as Row[]) || [];
        if (!bad) return null;
        return (
          <div className="panel-actions">
            <p className="error">{__t(`有 ${bad} 行含乱码（U+FFFD），常见于 GBK 被当成 UTF-8 读；可直接删掉重下，或就地替换。`)}</p>
            <ul className="mini-list">
              {samples.slice(0, 5).map((x, i) => (
                <li key={i} className="mono ellipsis" title={s(x.text)}>
                  {__t("第 {line} 行：{text}", { line: n(x.line), text: s(x.text) })}
                </li>
              ))}
            </ul>
          </div>
        );
      })()}
      <div className="row-inline wrap">
        <input className="input" placeholder={__t("查找")} value={find} onChange={(e) => setFind(e.target.value)} />
        <input className="input" placeholder={__t("替换为（留空 = 删除）")} value={repl} onChange={(e) => setRepl(e.target.value)} />
        <button className="btn ghost" disabled={!loaded || !raw} onClick={applyReplace}>
          {__t("全部替换")}</button>
        <button className="btn ghost" onClick={reloadFromDisk}>
          {__t("从磁盘重新载入")}</button>
      </div>
      <textarea
        className="input mono"
        rows={16}
        value={raw}
        placeholder={__t(loaded ? "" : "正在载入完整歌词…")}
        onChange={(e) => setText(e.target.value)}
        spellCheck={false}
      />
      <div className="row-inline">
        <input
          className="input"
          type="number"
          value={offset}
          min={min}
          max={max}
          step={50}
          onChange={(e) => setOffset(Number(e.target.value) || 0)}
        />
        <span className="muted">{__t(`毫秒（可调 ${min} … ${max}）`)}</span>
        <span className="spacer" />
        <button className="btn" disabled={busy === "offset" || !loaded} onClick={() => void applyOffset()}>
          {__t("应用偏移")}</button>
      </div>
    </Modal>
  );
}
