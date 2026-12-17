/** 单曲标签编辑：先 dry_run 预览，再确认写入；标签写盘会原地改文件。 */
import { useState } from "react";
import { apiUrl, post } from "../../api/client";
import { AlbumCover, Modal } from "../../components";
import { useUi } from "../../stores/ui";
import type { Track } from "../../api/types";
import { n, s, type Row } from "./common";
import { t as __t } from "../../i18n";

export function TagEditor({ track, dir, onClose, onSaved }: { track: Track; dir: string; onClose: () => void; onSaved: () => void }) {
  const rec = track as unknown as Row;
  const [form, setForm] = useState({
    title: s(rec.title) || s(rec.tag_title) || s(rec.name),
    artist: s(rec.artist) || s(rec.tag_artist),
    album_name: s(rec.tag_album) || s(rec.album_name),
    album_artist: s(rec.album_artist_tag) || s(rec.album_artist),
    track: s(rec.tag_track) || s(rec.track_no),
  });
  const [preview, setPreview] = useState("");
  const [busy, setBusy] = useState("");
  const [cover, setCover] = useState("");
  const [coverName, setCoverName] = useState("");

  const save = async (dry: boolean) => {
    setBusy(dry ? "dry" : "save");
    try {
      // 封面只在选了新图时才随请求带上：cover_data 是 base64（不带 data: 前缀），
      // 后端按 NormalizeCoverForEmbedding 统一转码后写进音频与封面缓存。
      const extra = cover ? { cover_data: cover, cover_name: coverName } : {};
      const res = await post<Row>("/api/tracks/tags/edit", { dir, ids: [track.id], ...form, ...extra, dry_run: dry });
      const failed = Array.isArray(res.failed) ? (res.failed as unknown[]).map((x) => s(x)) : [];
      const changed = n(res.changed);
      if (dry) {
        if (failed.length) setPreview(`预检：${failed.join("；")}`);
        else if (changed) setPreview(`将改 ${changed} 首的标签`);
        else setPreview("字段没变化，不需要写入");
      } else if (failed.length) {
        // 有曲目写入失败时不能提示「已写入」：保留弹窗并把失败原因摆出来。
        setPreview(`写入失败：${failed.join("；")}`);
        useUi.getState().toastErr(`标签写入失败：${failed.join("；")}`);
      } else if (!changed) {
        useUi.getState().toastWarn("字段没有变化，未写入");
        onClose();
      } else {
        useUi.getState().toastOk(`标签已写入（${changed} 首）`);
        onSaved();
        onClose();
      }
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const field = (key: keyof typeof form, label: string) => (
    <label className="field">
      <span className="field-label">{__t(label)}</span>
      <input className="input" value={form[key]} onChange={(e) => setForm({ ...form, [key]: e.target.value })} />
    </label>
  );

  return (
    <Modal
      title={__t("编辑标签")}
      subtitle={__t(s(rec.path))}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" disabled={busy === "dry"} onClick={() => void save(true)}>
            {__t("预检")}</button>
          <button className="btn primary" disabled={busy === "save"} onClick={() => void save(false)}>
            {__t("写入标签")}</button>
        </>
      }
    >
      {preview ? <p className="muted">{__t(preview)}</p> : null}
      {__t(field("title", "标题"))}
      {__t(field("artist", "演唱者"))}
      {__t(field("album_name", "专辑"))}
      {__t(field("album_artist", "专辑艺人"))}
      {__t(field("track", "音轨号"))}
      <div className="cover-edit row-inline wrap">
        <AlbumCover
          src={cover ? `data:image/jpeg;base64,${cover}` : apiUrl(`/api/track/cover?track_id=${encodeURIComponent(track.id)}`)}
          alt={__t("当前封面")}
          className="tag-cover"
        />
        <div>
          <div className="row-inline wrap">
            <label className="btn ghost tiny">
              {__t("选择封面图")}<input
                type="file"
                accept="image/*"
                hidden
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = "";
                  if (!f) return;
                  if (f.size > 12 * 1024 * 1024) {
                    useUi.getState().toastErr("封面图超过 12 MB，换一张小一点的");
                    return;
                  }
                  const reader = new FileReader();
                  reader.onload = () => {
                    const url = String(reader.result || "");
                    const b64 = url.slice(url.indexOf(",") + 1);
                    setCover(b64);
                    setCoverName(f.name);
                  };
                  reader.onerror = () => useUi.getState().toastErr("读取封面图失败");
                  reader.readAsDataURL(f);
                }}
              />
            </label>
            {cover ? (
              <button
                className="btn tiny ghost"
                onClick={() => {
                  setCover("");
                  setCoverName("");
                }}
              >
                {__t("撤销新封面")}</button>
            ) : null}
          </div>
          <p className="muted">{__t(cover ? `将写入：${coverName}` : "不选就只改文字标签，不动现有封面")}</p>
        </div>
      </div>
      <p className="muted">{__t("关闭「允许写回标签」时只改数据库；这里会同时改文件标签。")}</p>
    </Modal>
  );
}
