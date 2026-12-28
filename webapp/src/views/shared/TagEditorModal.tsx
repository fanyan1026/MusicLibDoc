/**
 * 入库前标签编辑：待整理预览与最近入库共用同一套表单与请求口径。
 *
 * 单首走 /api/organize/tags（支持 title/track，空值可清空）；
 * 批量走 /api/organize/tags/batch（只支持公共字段，空值表示不修改）。
 * 服务端仍会再校验文件必须位于待整理目录或本应用刚入库的账本目标内。
 */
import { useState } from "react";
import { Field, Modal } from "../../components";
import { post } from "../../api/client";
import { useUi } from "../../stores/ui";
import { t } from "../../i18n";

type TagFields = {
  title: string;
  artist: string;
  album_artist: string;
  album: string;
  year: string;
  track: string;
  disc: string;
  genre: string;
};

const ALL_KEYS: (keyof TagFields)[] = ["title", "artist", "album_artist", "album", "year", "track", "disc", "genre"];
const BATCH_KEYS: (keyof TagFields)[] = ["artist", "album_artist", "album", "year", "disc", "genre"];

function initialValues(initial: Partial<TagFields>): TagFields {
  return {
    title: initial.title || "",
    artist: initial.artist || "",
    album_artist: initial.album_artist || "",
    album: initial.album || "",
    year: initial.year || "",
    track: initial.track || "",
    disc: initial.disc || "",
    genre: initial.genre || "",
  };
}

type BatchResult = {
  ok?: boolean;
  canceled?: boolean;
  updated?: number;
  failed?: number;
  skipped?: number;
  errors?: string[];
};

type SingleResult = {
  ok?: boolean;
  in_library?: boolean;
  written?: boolean;
  partial?: boolean;
  aborted?: string;
};

type Props = {
  mode: "single" | "batch";
  src?: string;
  srcs?: string[];
  initial?: Partial<TagFields>;
  subtitle?: string;
  successNote?: string;
  onClose: () => void;
  onSaved: () => void;
};

export default function TagEditorModal({
  mode,
  src,
  srcs = [],
  initial = {},
  subtitle,
  successNote,
  onClose,
  onSaved,
}: Props) {
  const batch = mode === "batch";
  const keys = batch ? BATCH_KEYS : ALL_KEYS;
  const base = initialValues(initial);
  const [values, setValues] = useState<TagFields>(base);
  const [busy, setBusy] = useState(false);
  const toastErr = useUi((s) => s.toastErr);
  const toastOk = useUi((s) => s.toastOk);
  const toastWarn = useUi((s) => s.toastWarn);

  const save = async () => {
    const changed: Record<string, string> = {};
    for (const k of keys) {
      if (batch) {
        // 批量接口约定：空串=这项不修改，避免把整批人的专辑名清空。
        if (values[k].trim()) changed[k] = values[k].trim();
      } else if (values[k] !== base[k]) {
        // 单首按差异提交：没碰过的字段不回写，避免旧界面不知道的标签被清空。
        changed[k] = values[k].trim();
      }
    }
    if (!Object.keys(changed).length) {
      toastOk(batch ? "没有填写要修改的标签" : "标签没有变化");
      return;
    }
    if (!batch && !src) {
      toastErr("缺少要修改的文件");
      return;
    }
    if (batch && !srcs.length) {
      toastErr("没有选中要修改的曲目");
      return;
    }
    setBusy(true);
    try {
      if (batch) {
        const r = await post<BatchResult>("/api/organize/tags/batch", { srcs, ...changed });
        const failed = Number(r.failed || 0);
        const updated = Number(r.updated ?? srcs.length);
        const skipped = Number(r.skipped || 0);
        if (r.canceled) {
          toastWarn(t("ui.shared_tag_editor_modal.cancelled_wrote_tracks_left_unprocessed", { updated, skipped }));
        } else if (failed > 0 || r.ok === false) {
          // 批量接口按「能写就写」返回部分成功，必须把失败数说清楚，不能一律报成功。
          toastErr(
            t("ui.shared_tag_editor_modal.wrote_tracks_failed", {
              updated,
              failed,
              err: r.errors?.[0] || t("ui.shared_tag_editor_modal.see_task_log"),
            }),
          );
        } else {
          toastOk(t("ui.shared_tag_editor_modal.batch_wrote_tracks", { updated }));
        }
      } else {
        const r = await post<SingleResult>("/api/organize/tags", { src, ...changed });
        if (r.partial) {
          // 标签已经写盘但索引未同步：刷新列表并保留弹窗，不能报成功或让人误以为完全没写。
          toastErr(t("ui.shared_tag_editor_modal.tags_were_written_but_timed"));
          onSaved();
          return;
        }
        // 已进曲库的曲目后端会顺手刷新索引，提示要说清“已生效”，不要让人再点一次预览。
        toastOk(
          r.in_library
            ? "标签已写入，曲库索引已同步"
            : successNote || "标签已写入，重新预览后会按新标签计算目标路径",
        );
      }
      onSaved();
      onClose();
    } catch (e) {
      toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={t(batch ? "ui.common.batch_edit_tags_2" : "ui.common.edit_tags_3")}
      subtitle={subtitle || (batch ? t("ui.shared_tag_editor_modal.selected", { n: srcs.length }) : src)}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" onClick={onClose}>
            {t("ui.common.cancel")}</button>
          <button className="btn primary" disabled={busy} onClick={() => void save()}>
            {t(busy ? "ui.shared_tag_editor_modal.writing" : "ui.common.save_tags")}
          </button>
        </>
      }
    >
      <div className="grid-2">
        {!batch ? (
          <>
            <Field label={t("ui.shared_tag_editor_modal.title")}>
              <input className="input" value={values.title} onChange={(e) => setValues({ ...values, title: e.target.value })} />
            </Field>
            <Field label={t("ui.shared_tag_editor_modal.track_no")}>
              <input className="input" value={values.track} onChange={(e) => setValues({ ...values, track: e.target.value })} />
            </Field>
          </>
        ) : null}
        <Field label={t("ui.shared_tag_editor_modal.artist")}>
          <input className="input" value={values.artist} onChange={(e) => setValues({ ...values, artist: e.target.value })} />
        </Field>
        <Field label={t("ui.shared_tag_editor_modal.album_artist")}>
          <input className="input" value={values.album_artist} onChange={(e) => setValues({ ...values, album_artist: e.target.value })} />
        </Field>
        <Field label={t("ui.common.album")}>
          <input className="input" value={values.album} onChange={(e) => setValues({ ...values, album: e.target.value })} />
        </Field>
        <Field label={t("ui.shared_tag_editor_modal.year")}>
          <input className="input" value={values.year} onChange={(e) => setValues({ ...values, year: e.target.value })} />
        </Field>
        <Field label={t("ui.shared_tag_editor_modal.disc_number")}>
          <input className="input" value={values.disc} onChange={(e) => setValues({ ...values, disc: e.target.value })} />
        </Field>
        <Field label={t("ui.shared_tag_editor_modal.genre")}>
          <input className="input" value={values.genre} onChange={(e) => setValues({ ...values, genre: e.target.value })} />
        </Field>
      </div>
      <p className="muted">
        {t(batch ? "ui.shared_tag_editor_modal.blank_fields_stay_unchanged_batch" : "ui.shared_tag_editor_modal.only_changed_fields_are_submitted")}
      </p>
    </Modal>
  );
}
