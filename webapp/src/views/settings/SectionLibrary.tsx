/** 音乐库：扫描只读这些目录；目录自检与统计顺手摆在同一段。 */
import { Check, Field } from "../../components";
import { t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { DirProbePanel, TopDirsPanel } from "./Panels";

export function SectionLibrary({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-lib");
  return (
    <section id="sec-lib" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_library.music_library")}</h3>
      <Field label={t("ui.settings_section_library.music_library_folders")} hint={t("ui.settings_section_library.one_absolute_path_per_line")}>
        <textarea className="input mono" rows={3} value={draft.music_dirs} onChange={(e) => setd("music_dirs", e.target.value)} />
      </Field>
      <Field
        label={t("ui.settings_section_library.allowed_symlink_target_directories")}
        hint={t("ui.settings_section_library.optional_one_absolute_path_per")}
      >
        <textarea className="input mono" rows={2} value={draft.allowed_symlink_dirs} onChange={(e) => setd("allowed_symlink_dirs", e.target.value)} />
      </Field>
      <Field label={t("ui.settings_section_library.excluded_folders")} hint={t("ui.settings_section_library.one_folder_per_line_skips")}>
        <textarea className="input mono" rows={2} value={draft.exclude_dirs} onChange={(e) => setd("exclude_dirs", e.target.value)} />
      </Field>
      <Check checked={draft.skip_hidden} onChange={(v) => setd("skip_hidden", v)}>{t("ui.settings_section_library.skip_hidden_files_hidden_folders")}</Check>
      {!viewer ? (
        <div className="pane-actions">
          <button className="btn primary" disabled={saving} onClick={() => void save("sec-lib")}>
            {t("ui.common.save_music_library")}</button>
        </div>
      ) : null}
      <h4 className="sub-title">{t("ui.settings_section_library.directory_self_check_stats")}</h4>
      <DirProbePanel />
      <TopDirsPanel />
    </section>
  );
}
