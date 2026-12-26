/** 整理规则：待整理目录 → 目标音乐库，命名风格只是模板的快捷方式。 */
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import type { OrganizeDetectedStyle, OrganizePreset } from "../../api/types";
import type { Draft, SectionProps } from "./model";

type Props = SectionProps & {
  presets: OrganizePreset[];
  matchedPreset?: OrganizePreset;
  detected?: OrganizeDetectedStyle;
  applyPreset: (p?: OrganizePreset) => void;
  applyTemplate: (template: string) => void;
};

export function SectionOrganize({ draft, set, save, saving, viewer, presets, matchedPreset, detected, applyPreset, applyTemplate }: Props) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-org");
  return (
    <section id="sec-org" className="card-sec">
      <h3 className="section-title">{__t("整理规则")}</h3>
      <div className="grid-2">
        <Field label={__t("待整理目录")} hint={__t("新文件先丢这里，整理只从这里往外搬。")}>
          <input className="input mono" value={draft.inbox} onChange={(e) => setd("inbox", e.target.value)} />
        </Field>
        <Field label={__t("目标音乐库")} hint={__t("整理后的落点，必须在音乐库目录内。")}>
          <input className="input mono" value={draft.root} onChange={(e) => setd("root", e.target.value)} />
        </Field>
        <Field
          label={__t("命名风格")}
          hint={__t(matchedPreset?.note || "选择内置风格会把模板填进「命名模板」；没有选择时只用当前模板。")}
        >
          <select
            className="input"
            value={matchedPreset?.key || ""}
            onChange={(e) => applyPreset(presets.find((p) => p.key === e.target.value))}
          >
            <option value="">{__t("自定义（按当前模板）")}</option>
            {presets.map((p) => (
              <option key={p.key || p.name} value={p.key}>
                {__t(p.name)}{__t(p.key ? `（${p.key}）` : "")}
              </option>
            ))}
          </select>
        </Field>
        <Field label={__t("命名模板")} hint={__t("支持 {artist} {album} {title} {track} 等占位符；选命名风格会自动填成对应模板，也可手动改。")}>
          <input className="input mono" value={draft.template} onChange={(e) => setd("template", e.target.value)} />
        </Field>
        <Field label={__t("同名文件处理")} hint={__t("三态：仅替换较差音质 / 永不覆盖 / 总是覆盖。")}>
          <select className="input" value={draft.overwrite} onChange={(e) => setd("overwrite", e.target.value)}>
            <option value="quality">{__t("仅替换较差音质")}</option>
            <option value="never">{__t("永不覆盖")}</option>
            <option value="always">{__t("总是覆盖")}</option>
          </select>
        </Field>
        <Field label={__t("ffmpeg 路径")} hint={__t("留空用内置检测；填绝对路径可指定自编译版本。")}>
          <input className="input mono" value={draft.ffmpeg_path} onChange={(e) => setd("ffmpeg_path", e.target.value)} />
        </Field>
      </div>
      {detected?.template ? (
        <div className="row-inline wrap detected-style">
          <span className="muted">
            {__t("当前库形状：")}{__t(detected.note || "命中多数派路径")}（{__t(detected.matched || 0)}/{__t(detected.total || 0)} {__t(" 条）")}</span>
          <button
            className="btn tiny ghost"
            hidden={viewer}
            onClick={() => applyTemplate(detected.template || "")}
          >
            {__t("套用到命名模板")}</button>
        </div>
      ) : null}
      <Check checked={draft.reuse_album_dir} onChange={(v) => setd("reuse_album_dir", v)}>{__t("复用已有专辑目录（不另建同名新目录）")}</Check>
      <Check checked={draft.auto_ingest} onChange={(v) => setd("auto_ingest", v)}>{__t("待整理目录有变化时自动整理")}</Check>
      <div className="grid-2">
        <Field label={__t("自动整理延迟（秒）")} hint={__t("文件还在写入时先等一等（30–3600 秒）。")}>
          <input type="number" className="input" min={30} max={3600} value={draft.auto_ingest_delay} onChange={(e) => setd("auto_ingest_delay", Number(e.target.value))} />
        </Field>
        <Field label={__t("账本批量条数")} hint={__t("每成功落位多少首写一次入库账本（1–200）。越大写盘越少，崩溃时待核对的一批也越大。")}>
          <input type="number" className="input" min={1} max={200} value={draft.ledger_batch} onChange={(e) => setd("ledger_batch", Number(e.target.value))} />
        </Field>
      </div>
      <Check checked={draft.delete_source} onChange={(v) => setd("delete_source", v)}>{__t("整理成功后删除源文件（危险，默认关闭）")}</Check>
      <Check checked={draft.verify_integrity} onChange={(v) => setd("verify_integrity", v)}>{__t("入库前后做完整性校验")}</Check>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-org")}>
          {__t("保存整理规则")}</button>
      </div>
    </section>
  );
}
