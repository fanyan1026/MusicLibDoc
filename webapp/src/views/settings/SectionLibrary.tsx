/** 音乐库：扫描只读这些目录；目录自检与统计顺手摆在同一段。 */
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { DirProbePanel, TopDirsPanel } from "./Panels";

export function SectionLibrary({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-lib");
  return (
    <section id="sec-lib" className="card-sec">
      <h3 className="section-title">{__t("音乐库")}</h3>
      <Field label={__t("音乐库目录")} hint={__t("每行一个绝对路径；扫描只读这些目录。")}>
        <textarea className="input mono" rows={3} value={draft.music_dirs} onChange={(e) => setd("music_dirs", e.target.value)} />
      </Field>
      <Field label={__t("排除目录")} hint={__t("每行一个，命中前缀的目录不扫描。")}>
        <textarea className="input mono" rows={2} value={draft.exclude_dirs} onChange={(e) => setd("exclude_dirs", e.target.value)} />
      </Field>
      <Check checked={draft.skip_hidden} onChange={(v) => setd("skip_hidden", v)}>{__t("跳过隐藏文件与隐藏目录")}</Check>
      {!viewer ? (
        <div className="pane-actions">
          <button className="btn primary" disabled={saving} onClick={() => void save("sec-lib")}>
            {__t("保存音乐库")}</button>
        </div>
      ) : null}
      <h4 className="sub-title">{__t("目录自检与统计")}</h4>
      <DirProbePanel />
      <TopDirsPanel />
    </section>
  );
}
