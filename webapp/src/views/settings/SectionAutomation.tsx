/** 自动刮削：定时处理新增与变更；状态条与「立即检查」跟着这一段走。 */
import { useEffect, useState } from "react";
import { get, post } from "../../api/client";
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { asText, type Draft, type SectionProps } from "./model";

export function SectionAutomation({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-auto");
  return (
    <section id="sec-auto" className="card-sec">
      <h3 className="section-title">{__t("自动刮削")}</h3>
      <Check checked={draft.auto_scrape} onChange={(v) => setd("auto_scrape", v)}>{__t("定时自动处理新增与变更的曲目")}</Check>
      <div className="grid-2">
        <Field label={__t("单批上限")} hint={__t("一轮最多处理多少首，避免一次扫爆平台接口。")}>
          <input type="number" className="input" min={1} max={1000} value={draft.auto_scrape_batch} onChange={(e) => setd("auto_scrape_batch", Number(e.target.value))} />
        </Field>
        <Field label={__t("目录监听防抖（秒）")} hint={__t("文件还在拷贝时先等，5–300 秒。")}>
          <input type="number" className="input" min={5} max={300} value={draft.watch_debounce} onChange={(e) => setd("watch_debounce", Number(e.target.value))} />
        </Field>
      </div>
      <Check checked={draft.watch} onChange={(v) => setd("watch", v)}>{__t("监听音乐库目录变化（远程挂载没有 inotify，需要手动「立即检查」）")}</Check>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-auto")}>
          {__t("保存自动刮削")}</button>
        <AutoScrapePanel />
      </div>
    </section>
  );
}

/** last_run 可能是 Unix 秒/毫秒时间戳，直接显示会看到一串数字；统一成本地时间。 */
function fmtRunTime(v: unknown): string {
  const n = typeof v === "number" ? v : Number(v);
  if (!n || !Number.isFinite(n)) return asText(v);
  const d = new Date(n < 1e12 ? n * 1000 : n);
  return Number.isNaN(d.getTime()) ? asText(v) : d.toLocaleString();
}

/** 自动刮削状态 + 立即检查：状态只读，POST 才真跑一轮。 */
function AutoScrapePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [state, setState] = useState<Record<string, unknown> | null>(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setState(await get<Record<string, unknown>>("/api/auto-scrape"));
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const runNow = async () => {
    setBusy(true);
    try {
      const r = await post<Record<string, unknown>>("/api/auto-scrape", {});
      useUi.getState().toastOk(asText(r.message) || "已开始一轮自动检查");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="panel-actions inline">
      <span className="badge badge-muted">
        {state
          ? __t("上次 {time} · {status}", {
              time: fmtRunTime(state.last_run) || "—",
              status: asText(state.last_status) ? __t(asText(state.last_status)) : __t("未运行"),
            })
          : __t("状态读取中…")}
      </span>
      <button className="btn ghost" disabled={busy} hidden={viewer} onClick={() => void runNow()}>
        {__t("立即检查新增 / 变更")}</button>
    </div>
  );
}
