/** 整理规则：待整理目录 → 目标音乐库，命名风格只是模板的快捷方式。 */
import { Check, Field } from "../../components";
import { t, trText } from "../../i18n";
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
      <h3 className="section-title">{t("ui.settings_section_organize.organize_rules")}</h3>
      <div className="grid-2">
        <Field label={t("ui.settings_section_organize.staging_folder")} hint={t("ui.settings_section_organize.drop_new_files_here_organizing")}>
          <input className="input mono" value={draft.inbox} onChange={(e) => setd("inbox", e.target.value)} />
        </Field>
        <Field label={t("ui.settings_section_organize.target_music_library")} hint={t("ui.settings_section_organize.destination_after_organizing_must_be")}>
          <input className="input mono" value={draft.root} onChange={(e) => setd("root", e.target.value)} />
        </Field>
        <Field
          label={t("ui.settings_section_organize.naming_style")}
          hint={matchedPreset?.note ? trText(matchedPreset.note) : t("ui.settings_section_organize.choosing_built_in_style_fills")}
        >
          <select
            className="input"
            value={matchedPreset?.key || ""}
            onChange={(e) => applyPreset(presets.find((p) => p.key === e.target.value))}
          >
            <option value="">{t("ui.settings_section_organize.custom_use_current_template")}</option>
            {presets.map((p) => (
              <option key={p.key || p.name} value={p.key}>
                {trText(p.name)}{p.key ? `（${p.key}）` : ""}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("ui.settings_section_organize.naming_template")} hint={t("ui.settings_section_organize.supports_placeholders_like_choosing_style")}>
          <input className="input mono" value={draft.template} onChange={(e) => setd("template", e.target.value)} />
        </Field>
        <Field label={t("ui.settings_section_organize.same_file_handling")} hint={t("ui.settings_section_organize.three_modes_replace_only_worse")}>
          <select className="input" value={draft.overwrite} onChange={(e) => setd("overwrite", e.target.value)}>
            <option value="quality">{t("ui.settings_section_organize.replace_only_worse_quality")}</option>
            <option value="never">{t("ui.settings_section_organize.never_overwrite")}</option>
            <option value="always">{t("ui.settings_section_organize.always_overwrite")}</option>
          </select>
        </Field>
        <Field label={t("ui.settings_section_organize.ffmpeg_path")} hint={t("ui.settings_section_organize.blank_uses_auto_detection_absolute")}>
          <input className="input mono" value={draft.ffmpeg_path} onChange={(e) => setd("ffmpeg_path", e.target.value)} />
        </Field>
      </div>
      {detected?.template ? (
        <div className="row-inline wrap detected-style">
          <span className="muted">
            {t("ui.settings_section_organize.library_layout")}{detected.note ? trText(detected.note) : t("ui.settings_section_organize.use_majority_path")}（{detected.matched || 0}/{detected.total || 0} {t("ui.settings_section_organize.entries")}</span>
          <button
            className="btn tiny ghost"
            hidden={viewer}
            onClick={() => applyTemplate(detected.template || "")}
          >
            {t("ui.settings_section_organize.apply_to_naming_template")}</button>
        </div>
      ) : null}
      <Check checked={draft.reuse_album_dir} onChange={(v) => setd("reuse_album_dir", v)}>{t("ui.settings_section_organize.reuse_existing_album_directories_do")}</Check>
      <Check checked={draft.auto_ingest} onChange={(v) => setd("auto_ingest", v)}>{t("ui.settings_section_organize.auto_organize_when_staging_folder")}</Check>
      <div className="grid-2">
        <Field label={t("ui.settings_section_organize.auto_organize_delay_sec")} hint={t("ui.settings_section_organize.wait_while_file_is_still")}>
          <input type="number" className="input" min={30} max={3600} value={draft.auto_ingest_delay} onChange={(e) => setd("auto_ingest_delay", Number(e.target.value))} />
        </Field>
        <Field label={t("ui.settings_section_organize.ledger_batch_size")} hint={t("ui.settings_section_organize.write_intake_ledger_after_this")}>
          <input type="number" className="input" min={1} max={200} value={draft.ledger_batch} onChange={(e) => setd("ledger_batch", Number(e.target.value))} />
        </Field>
      </div>
      <Check checked={draft.delete_source} onChange={(v) => setd("delete_source", v)}>{t("ui.settings_section_organize.delete_source_files_after_organizing")}</Check>
      <Check checked={draft.verify_integrity} onChange={(v) => setd("verify_integrity", v)}>{t("ui.settings_section_organize.verify_integrity_before_and_after")}</Check>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-org")}>
          {t("ui.settings_section_organize.save_organize_rules")}</button>
      </div>
    </section>
  );
}
