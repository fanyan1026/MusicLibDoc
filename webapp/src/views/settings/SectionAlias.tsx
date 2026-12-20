/** 歌手与归类：手工别名优先于内置清单；联网建议与地区分配是动作面板。 */
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { AliasSuggestPanel, RegionsPanel } from "./RegionsPanel";

export function SectionAlias({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-alias");
  return (
    <section id="sec-alias" className="card-sec">
      <h3 className="section-title">{__t("歌手与归类")}</h3>
      <Check checked={draft.artist_alias_seed} onChange={(v) => setd("artist_alias_seed", v)}>{__t("自动套用内置中英文别名清单")}</Check>
      <Field label={__t("手工别名清单")} hint={__t("每行「别名 = 主名」；手工项优先于内置清单，最多 500 行。")}>
        <textarea className="input mono" rows={4} value={draft.artist_aliases} onChange={(e) => setd("artist_aliases", e.target.value)} />
      </Field>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-alias")}>
          {__t("保存别名")}</button>
      </div>
      <h4 className="sub-title">{__t("联网查询别名")}</h4>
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
      <h4 className="sub-title">{__t("歌手地区分配")}</h4>
      <RegionsPanel />
    </section>
  );
}
