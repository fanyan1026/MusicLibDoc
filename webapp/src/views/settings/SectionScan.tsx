/** 扫描与标签：并发/节流只影响耗时与 CPU 占用，标签开关决定是否回写文件。 */
import { Check, Field } from "../../components";
import { t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { ScanSkippedPanel } from "./Panels";

export function SectionScan({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-scan");
  return (
    <section id="sec-scan" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_scan.scan_tags")}</h3>
      <div className="grid-2">
        <Field label={t("ui.settings_section_scan.scan_concurrency")} hint={t("ui.settings_section_scan.0_default_4_workers_2")}>
          <input type="number" className="input" min={0} max={8} value={draft.scan_workers} onChange={(e) => setd("scan_workers", Number(e.target.value))} />
        </Field>
        <Field label={t("ui.settings_section_scan.scan_throttling")} hint={t("ui.settings_section_scan.only_affects_cpu_usage_and")}>
          <select className="input" value={draft.scan_pace} onChange={(e) => setd("scan_pace", e.target.value)}>
            <option value="full">{t("ui.settings_section_scan.full_speed")}</option>
            <option value="balanced">{t("ui.settings_section_scan.balanced")}</option>
            <option value="gentle">{t("ui.settings_section_scan.gentle")}</option>
          </select>
        </Field>
        <Field label={t("ui.settings_section_scan.minimum_match_score")} hint={t("ui.settings_section_scan.passing_score_for_album_matching")}>
          <input type="number" className="input" min={0} max={100} value={draft.min_match_score} onChange={(e) => setd("min_match_score", Number(e.target.value))} />
        </Field>
      </div>
      <Check checked={draft.tag_write} onChange={(v) => setd("tag_write", v)}>{t("ui.settings_section_scan.write_back_to_tags_off")}</Check>
      <Check checked={draft.rename_audio_with_lrc} onChange={(v) => setd("rename_audio_with_lrc", v)}>{t("ui.settings_section_scan.rename_audio_file_when_lyric")}</Check>
      <Check checked={draft.write_instrumental_lrc} onChange={(v) => setd("write_instrumental_lrc", v)}>{t("ui.settings_section_scan.write_instrumental_placeholder_lyric")}</Check>
      <Check checked={draft.verify_skip_instrumental} onChange={(v) => setd("verify_skip_instrumental", v)}>{t("ui.settings_section_scan.skip_instrumentals_in_lossless_checks")}</Check>
      {!viewer ? (
        <div className="pane-actions">
          <button className="btn primary" disabled={saving} onClick={() => void save("sec-scan")}>
            {t("ui.settings_section_scan.save_scan_settings")}</button>
        </div>
      ) : null}
      <h4 className="sub-title">{t("ui.settings_section_scan.scan_diagnostics")}</h4>
      <ScanSkippedPanel />
    </section>
  );
}
