/** 歌手与归类：手工别名优先于内置清单；联网建议与地区分配是动作面板。 */
import { Check, Field } from "../../components";
import { t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { AliasSuggestPanel, RegionsPanel } from "./RegionsPanel";

export function SectionAlias({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-alias");
  return (
    <section id="sec-alias" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_alias.artists_classification")}</h3>
      <Check checked={draft.artist_alias_seed} onChange={(v) => setd("artist_alias_seed", v)}>{t("ui.settings_section_alias.automatically_apply_built_in_chinese")}</Check>
      <Field label={t("ui.settings_section_alias.manual_alias_list")} hint={t("ui.settings_section_alias.one_alias_primary_per_line")}>
        <textarea className="input mono" rows={4} value={draft.artist_aliases} onChange={(e) => setd("artist_aliases", e.target.value)} />
      </Field>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-alias")}>
          {t("ui.settings_section_alias.save_aliases")}</button>
      </div>
      <h4 className="sub-title">{t("ui.settings_section_alias.look_up_aliases_online")}</h4>
      <AliasSuggestPanel
        onApply={(lines) => {
          const merged = new Set(
            (draft.artist_aliases + "\n" + lines.join("\n"))
              .split("\n")
              .map((x) => x.trim())
              .filter(Boolean),
          );
          setd("artist_aliases", Array.from(merged).join("\n"));
        }}
      />
      <h4 className="sub-title">{t("ui.settings_section_alias.artist_region_assignment")}</h4>
      <RegionsPanel />
    </section>
  );
}
