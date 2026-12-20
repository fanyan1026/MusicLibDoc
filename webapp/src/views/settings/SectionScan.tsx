/** 扫描与标签：并发/节流只影响耗时与 CPU 占用，标签开关决定是否回写文件。 */
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { ScanSkippedPanel } from "./Panels";

export function SectionScan({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-scan");
  return (
    <section id="sec-scan" className="card-sec">
      <h3 className="section-title">{__t("扫描与标签")}</h3>
      <div className="grid-2">
        <Field label={__t("扫描并发")} hint={__t("0 = 用默认并发 4；机械盘建议 2–4，SSD 可到 8。")}>
          <input type="number" className="input" min={0} max={8} value={draft.scan_workers} onChange={(e) => setd("scan_workers", Number(e.target.value))} />
        </Field>
        <Field label={__t("扫描节流")} hint={__t("只影响扫描期间的 CPU 占用与耗时，不改变扫描结果。")}>
          <select className="input" value={draft.scan_pace} onChange={(e) => setd("scan_pace", e.target.value)}>
            <option value="full">{__t("全速（不限速，约半分钟）")}</option>
            <option value="balanced">{__t("均衡（约 80 首/秒，1 分钟级）")}</option>
            <option value="gentle">{__t("温和（约 20 首/秒，大库约 5 分钟）")}</option>
          </select>
        </Field>
        <Field label={__t("最低匹配分")} hint={__t("自动匹配专辑的及格线，越高越保守。")}>
          <input type="number" className="input" min={0} max={100} value={draft.min_match_score} onChange={(e) => setd("min_match_score", Number(e.target.value))} />
        </Field>
      </div>
      <Check checked={draft.tag_write} onChange={(v) => setd("tag_write", v)}>{__t("允许写回标签（关闭后改标签只改数据库）")}</Check>
      <Check checked={draft.rename_audio_with_lrc} onChange={(v) => setd("rename_audio_with_lrc", v)}>{__t("歌词文件改名时同步音频文件名")}</Check>
      <Check checked={draft.write_instrumental_lrc} onChange={(v) => setd("write_instrumental_lrc", v)}>{__t("给纯音乐写「纯音乐」占位歌词")}</Check>
      <Check checked={draft.verify_skip_instrumental} onChange={(v) => setd("verify_skip_instrumental", v)}>{__t("无损检测跳过纯音乐")}</Check>
      {!viewer ? (
        <div className="pane-actions">
          <button className="btn primary" disabled={saving} onClick={() => void save("sec-scan")}>
            {__t("保存扫描设置")}</button>
        </div>
      ) : null}
      <h4 className="sub-title">{__t("扫描诊断")}</h4>
      <ScanSkippedPanel />
    </section>
  );
}
