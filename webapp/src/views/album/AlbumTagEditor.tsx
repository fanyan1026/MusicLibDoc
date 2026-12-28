/**
 * 专辑级信息：只改专辑名/专辑艺人，先预览再写入，整张曲目一起改。
 * 曲目演唱者因合辑里逐首不同，不放在专辑级表单里（后端本接口也只认 album_name / album_artist
 * 与 tracks[] 逐首覆盖），单曲演唱者在「编辑标签」里改。
 */
import { useState } from "react";
import { post } from "../../api/client";
import { Modal } from "../../components";
import { useUi } from "../../stores/ui";
import type { Album } from "../../api/types";
import { n, partialTagMessage, s, type Row } from "./common";
import { t, trText, type MessageKey } from "../../i18n";

export function AlbumTagEditor({ album, onClose, onSaved }: { album: Album; onClose: () => void; onSaved: () => void }) {
  const [form, setForm] = useState({
    album_name: album.name || "",
    album_artist: album.artist || "",
  });
  const [preview, setPreview] = useState("");
  const [busy, setBusy] = useState("");

  const save = async (dry: boolean) => {
    setBusy(dry ? "dry" : "save");
    try {
      const res = await post<Row>("/api/album/meta/edit", { album_id: album.id, dir: album.dir, ...form, dry_run: dry });
      const failed = Array.isArray(res.failed) ? (res.failed as unknown[]).map((x) => s(x)) : [];
      const changed = n(res.changed);
      if (res.partial) {
        const msg = partialTagMessage(changed, failed);
        setPreview(msg);
        useUi.getState().toastErr(trText(msg));
        if (changed > 0) onSaved();
        return;
      }
      if (dry) {
        if (failed.length) setPreview(`预检：${failed.join("；")}`);
        else if (changed) setPreview(`将改动 ${changed} 首`);
        else setPreview("字段没变化，不需要写入");
      } else if (failed.length) {
        setPreview(`写入失败：${failed.join("；")}`);
        useUi.getState().toastErr(`专辑信息写入失败：${failed.join("；")}`);
      } else if (!changed) {
        useUi.getState().toastWarn("字段没有变化，未写入");
        onClose();
      } else {
        useUi.getState().toastOk(`专辑信息已写入（${changed} 首）`);
        onSaved();
        onClose();
      }
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <Modal
      title={t("ui.common.edit_album_info")}
      subtitle={album.dir}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" disabled={busy === "dry"} onClick={() => void save(true)}>
            {t("ui.common.precheck")}</button>
          <button className="btn primary" disabled={busy === "save"} onClick={() => void save(false)}>
            {t("ui.common.write_album")}</button>
        </>
      }
    >
      {preview ? <p className="muted">{trText(preview)}</p> : null}
      {(
        [
          ["album_name", "ui.album_extra.album_title"],
          ["album_artist", "ui.shared_tag_editor_modal.album_artist"],
        ] as Array<[keyof typeof form, MessageKey]>
      ).map(([k, label]) => (
        <label key={k} className="field">
          <span className="field-label">{t(label)}</span>
          <input className="input" value={form[k]} onChange={(e) => setForm({ ...form, [k]: e.target.value })} />
        </label>
      ))}
      <p className="muted">{t("ui.album_tag_editor.updates_tags_and_library_records")}</p>
    </Modal>
  );
}
