/** 歌词来源：平台开关集合由后端提供，前端只按返回的键渲染。 */
import { Field } from "../../components";
import { t as __t } from "../../i18n";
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
      <h3 className="section-title">{__t("歌词来源")}</h3>
      <div className="checks">
        {providerKeys.map((k) => (
          <label key={k} className="check">
            <input
              type="checkbox"
              checked={!!draft.providers[k]}
              onChange={(e) => setd("providers", { ...draft.providers, [k]: e.target.checked })}
            />
            {__t(PROVIDER_LABELS[k] || k)}
          </label>
        ))}
      </div>
      <div className="grid-2">
        <Field label={__t("LRCLIB 联系邮箱")} hint={__t("LRCLIB 要求带联系方式，否则会被限速。")}>
          <input className="input" value={draft.lrclib_contact} onChange={(e) => setd("lrclib_contact", e.target.value)} />
        </Field>
        <Field label="LRCLIB App ID" hint={__t("默认 MusicLibDoc；会作为 App-Id 请求头发给 LRCLIB。")}>
          <input className="input mono" value={draft.lrclib_app_id} onChange={(e) => setd("lrclib_app_id", e.target.value)} />
        </Field>
      </div>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-lyric")}>
          {__t("保存歌词设置")}</button>
      </div>
    </section>
  );
}
