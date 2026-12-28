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
import { t as __t } from "../../i18n";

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
          toastWarn(__t("已取消：已写入 {updated} 首，{skipped} 首未处理", { updated, skipped }));
        } else if (failed > 0 || r.ok === false) {
          // 批量接口按「能写就写」返回部分成功，必须把失败数说清楚，不能一律报成功。
          toastErr(
            __t("已写入 {updated} 首，{failed} 首失败：{err}", {
              updated,
              failed,
              err: r.errors?.[0] || __t("请查看任务日志"),
            }),
          );
        } else {
          toastOk(__t("已批量写入 {updated} 首", { updated }));
        }
      } else {
        const r = await post<SingleResult>("/api/organize/tags", { src, ...changed });
        if (r.partial) {
          // 标签已经写盘但索引未同步：刷新列表并保留弹窗，不能报成功或让人误以为完全没写。
          toastErr(__t("标签已写入，但写入排队超时，曲库索引未同步，请重新预检或扫描"));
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
      title={__t(batch ? "批量修改标签" : "修改标签")}
      subtitle={subtitle || (batch ? __t("已选 {n} 首", { n: srcs.length }) : src)}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" onClick={onClose}>
            {__t("取消")}</button>
          <button className="btn primary" disabled={busy} onClick={() => void save()}>
            {__t(busy ? "正在写入…" : "保存标签")}
          </button>
        </>
      }
    >
      <div className="grid-2">
        {!batch ? (
          <>
            <Field label={__t("标题")}>
              <input className="input" value={values.title} onChange={(e) => setValues({ ...values, title: e.target.value })} />
            </Field>
            <Field label={__t("曲号")}>
              <input className="input" value={values.track} onChange={(e) => setValues({ ...values, track: e.target.value })} />
            </Field>
          </>
        ) : null}
        <Field label={__t("演唱者")}>
          <input className="input" value={values.artist} onChange={(e) => setValues({ ...values, artist: e.target.value })} />
        </Field>
        <Field label={__t("专辑艺人")}>
          <input className="input" value={values.album_artist} onChange={(e) => setValues({ ...values, album_artist: e.target.value })} />
        </Field>
        <Field label={__t("专辑")}>
          <input className="input" value={values.album} onChange={(e) => setValues({ ...values, album: e.target.value })} />
        </Field>
        <Field label={__t("年份")}>
          <input className="input" value={values.year} onChange={(e) => setValues({ ...values, year: e.target.value })} />
        </Field>
        <Field label={__t("碟号")}>
          <input className="input" value={values.disc} onChange={(e) => setValues({ ...values, disc: e.target.value })} />
        </Field>
        <Field label={__t("流派")}>
          <input className="input" value={values.genre} onChange={(e) => setValues({ ...values, genre: e.target.value })} />
        </Field>
      </div>
      <p className="muted">
        {__t(batch ? "留空的项目不会修改；批量只写公共字段，标题与曲号请逐首改。" : "只提交改动过的字段；清空某项即删除这个标签。")}
      </p>
    </Modal>
  );
}
