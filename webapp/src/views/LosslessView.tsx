/**
 * 无损检测：把「整轨是真无损还是假无损」的结论汇总出来。
 *
 * 结论由扫描/检测任务写回每首曲目的 lossless.level（ok / suspect / fake / unknown），
 * 页面只做聚合与筛选，不另开列表接口；
 * 「重新检测」是启动一个后台任务（写操作），进度回到顶栏任务条。
 */
import { useMemo, useState } from "react";
import { post } from "../api/client";
import { Badge, Empty, SpectrumModal } from "../components";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import type { Track } from "../api/types";
import { t as __t } from "../i18n";

/** 后端写回的结论字段是 level；issues 里的 fake_lossless 是旧口径的兜底。 */
function levelOf(t: Track): string {
  const lv = (t.lossless?.level || "").trim();
  if (lv) return lv;
  if ((t.issues || []).some((i) => i.code === "fake_lossless")) return "fake";
  return "";
}

function verdictBadge(level: string) {
  if (level === "fake") return <Badge kind="bad">{__t("假无损")}</Badge>;
  if (level === "suspect") return <Badge kind="warn">{__t("可疑")}</Badge>;
  if (level === "ok") return <Badge kind="ok">{__t("无损")}</Badge>;
  if (level === "unknown") return <Badge kind="info">{__t("未判定")}</Badge>;
  return <Badge kind="muted">{__t("未检测")}</Badge>;
}

export default function LosslessView() {
  const trackMap = useLibrary((s) => s.tracks);
  const tracks = useMemo(() => Object.values(trackMap), [trackMap]);
  const [filter, setFilter] = useState<"all" | "fake" | "suspect" | "real" | "unchecked">("all");
  const [spectrum, setSpectrum] = useState<{ id: string; title: string } | null>(null);
  const [busy, setBusy] = useState(false);

  const rows = useMemo(
    () =>
      tracks
        .map((t) => ({ t, level: levelOf(t) }))
        .filter((r) => {
          if (filter === "all") return true;
          if (filter === "unchecked") return !r.level || r.level === "unknown";
          if (filter === "real") return r.level === "ok";
          return r.level === filter;
        }),
    [tracks, filter],
  );

  const counts = useMemo(() => {
    let fake = 0;
    let suspect = 0;
    let real = 0;
    let unchecked = 0;
    tracks.forEach((t) => {
      const lv = levelOf(t);
      if (lv === "fake") fake += 1;
      else if (lv === "suspect") suspect += 1;
      else if (lv === "ok") real += 1;
      else unchecked += 1;
    });
    return { fake, suspect, real, unchecked, total: tracks.length };
  }, [tracks]);

  const run = async () => {
    setBusy(true);
    try {
      // 后端只认 force：force=true 才会连「文件签名没变、已有结论」的曲目一起重算。
      await post("/api/lossless", { force: true });
      useUi.getState().toastOk("已开始无损检测，完成后刷新曲库");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t("无损检测")}</h2>
          <p className="muted">{__t(`${counts.total} 首 · 无损 ${counts.real} · 可疑 ${counts.suspect} · 假无损 ${counts.fake} · 未检测 ${counts.unchecked}`)}</p>
        </div>
        <div className="pane-actions">
          <button className="btn primary" disabled={busy} onClick={() => void run()}>
            {__t("重新检测")}</button>
        </div>
      </header>

      <div className="chips">
        {[
          { k: "all", label: `全部 ${counts.total}` },
          { k: "real", label: `无损 ${counts.real}` },
          { k: "suspect", label: `可疑 ${counts.suspect}` },
          { k: "fake", label: `假无损 ${counts.fake}` },
          { k: "unchecked", label: `未检测 ${counts.unchecked}` },
        ].map((f) => (
          <button key={f.k} className={`chip ${filter === f.k ? "active" : ""}`} onClick={() => setFilter(f.k as typeof filter)}>
            {__t(f.label)}
          </button>
        ))}
      </div>

      {!rows.length ? <Empty title={__t(filter === "unchecked" ? "所有曲目都检测过了" : "没有符合条件的曲目")} hint={__t("结论由扫描写入；没跑过就先扫描一次。")} /> : null}

      {rows.length ? (
        <div className="rows">
          {rows.slice(0, 300).map(({ t, level }) => (
            <div key={t.id} className="row">
              <div className="row-main">
                <strong className="ellipsis">{__t(t.title || t.name)}</strong>
                <span className="muted ellipsis">{__t(`${t.artist || "未知"} · ${t.album_name || ""}`)}</span>
                <span className="muted ellipsis mono">{__t(t.path)}</span>
              </div>
              <div className="row-tags">
                {__t(verdictBadge(level))}
                {t.lossless?.cutoff_hz && t.lossless.cutoff_hz > 0 ? <span className="muted">{__t(`截止 ${t.lossless.cutoff_hz} Hz`)}</span> : null}
                {t.lossless?.eff_bits ? <span className="muted">{__t(`有效 ${t.lossless.eff_bits} bit`)}</span> : null}
              </div>
              <div className="row-actions">
                <button className="btn tiny" onClick={() => setSpectrum({ id: t.id, title: t.title || t.name || t.id })}>
                  {__t("看频谱")}</button>
              </div>
            </div>
          ))}
        </div>
      ) : null}

      {spectrum ? <SpectrumModal trackId={spectrum.id} title={__t(spectrum.title)} onClose={() => setSpectrum(null)} /> : null}
    </section>
  );
}
