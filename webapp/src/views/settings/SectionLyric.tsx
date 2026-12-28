/** 歌词来源：平台开关集合由后端提供，前端只按返回的键渲染。 */
import { Field } from "../../components";
import { t, trText } from "../../i18n";
import type { Draft, SectionProps } from "./model";

type Props = SectionProps & { providerKeys: string[] };

const PROVIDER_LABELS: Record<string, string> = {
  kugou: "酷狗",
  kuwo: "酷我",
  qq: "QQ 音乐",
  netease: "网易云音乐",
  lrclib: "LRCLIB",
};

export function SectionLyric({ draft, set, save, saving, viewer, providerKeys }: Props) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-lyric");
  return (
    <section id="sec-lyric" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_lyric.lyrics_sources")}</h3>
      <div className="checks">
        {providerKeys.map((k) => (
          <label key={k} className="check">
            <input
              type="checkbox"
              checked={!!draft.providers[k]}
              onChange={(e) => setd("providers", { ...draft.providers, [k]: e.target.checked })}
            />
            {trText(PROVIDER_LABELS[k] || k)}
          </label>
        ))}
      </div>
      <div className="grid-2">
        <Field label={t("ui.settings_section_lyric.lrclib_contact_email")} hint={t("ui.settings_section_lyric.lrclib_requires_contact_info_otherwise")}>
          <input className="input" value={draft.lrclib_contact} onChange={(e) => setd("lrclib_contact", e.target.value)} />
        </Field>
        <Field label="LRCLIB App ID" hint={t("ui.settings_section_lyric.defaults_to_musiclibdoc_sent_to")}>
          <input className="input mono" value={draft.lrclib_app_id} onChange={(e) => setd("lrclib_app_id", e.target.value)} />
        </Field>
      </div>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-lyric")}>
          {t("ui.settings_section_lyric.save_lyrics_settings")}</button>
      </div>
    </section>
  );
}
