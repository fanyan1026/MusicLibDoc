/**
 * 无损检测：把「整轨是真无损还是假无损」的结论汇总出来。
 *
 * 列表与计数走 /api/tracks/page 服务端分页/筛选，不再拉取整个曲库；
 * 结论由扫描/检测任务写回每首曲目的 lossless.level（ok / suspect / fake / unknown），
 * 「重新检测」是启动一个后台任务（写操作），进度回到顶栏任务条。
 */
import { useEffect, useState } from "react";
import { get, post } from "../api/client";
import { Badge, Empty, SpectrumModal } from "../components";
import { useLibrary } from "../stores/library";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import type { Track } from "../api/types";
import { t as __t } from "../i18n";

const PAGE_SIZE = 100;

type Counts = { real: number; suspect: number; fake: number; unchecked: number; total: number };

type PageResp = {
  tracks?: Track[];
  total?: number;
  page?: number;
  has_more?: boolean;
  skipped?: number;
  lossless_counts?: Partial<Counts>;
};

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
  const viewer = useAuth((s) => s.viewer);
  const libRev = useLibrary((s) => s.revision);
  const [filter, setFilter] = useState<"all" | "fake" | "suspect" | "real" | "unchecked">("all");
  const [page, setPage] = useState(0);
  const [rows, setRows] = useState<Track[]>([]);
  const [total, setTotal] = useState(0);
  const [skipped, setSkipped] = useState(0);
  const [counts, setCounts] = useState<Counts>({ real: 0, suspect: 0, fake: 0, unchecked: 0, total: 0 });
  const [reload, setReload] = useState(0);
  const [spectrum, setSpectrum] = useState<{ id: string; title: string } | null>(null);
  const [busy, setBusy] = useState(false);
  // 加载失败与「确实没有曲目」是两种状态：不能都显示成空列表。
  const [loadErr, setLoadErr] = useState("");
  // 首次请求返回前不能显示「所有曲目都检测过了」，否则慢盘/大库会闪一下误导结论。
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    const params = new URLSearchParams({
      page: String(page + 1),
      page_size: String(PAGE_SIZE),
      lossless: filter,
      with: "lossless",
    });
    get<PageResp>(`/api/tracks/page?${params.toString()}`)
      .then((res) => {
        if (!alive) return;
        setLoading(false);
        setLoadErr("");
        setRows(res.tracks || []);
        setTotal(Number(res.total) || 0);
        setSkipped(Number(res.skipped) || 0);
        const c = res.lossless_counts || {};
        setCounts({
          real: Number(c.real) || 0,
          suspect: Number(c.suspect) || 0,
          fake: Number(c.fake) || 0,
          unchecked: Number(c.unchecked) || 0,
          total: Number(c.total) || 0,
        });
      })
      .catch((e) => {
        if (!alive) return;
        setLoading(false);
        setLoadErr((e as Error)?.message || "load failed");
        setRows([]);
        setTotal(0);
        setSkipped(0);
      });
    return () => {
      alive = false;
    };
  }, [filter, page, libRev, reload]);

  const run = async () => {
    setBusy(true);
    try {
      // 后端只认 force：force=true 才会连「文件签名没变、已有结论」的曲目一起重算。
      await post("/api/lossless", { force: true });
      useUi.getState().toastOk("已开始无损检测，完成后刷新曲库");
      setReload((n) => n + 1);
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t("无损检测")}</h2>
          <p className="muted">{__t(`${counts.total} 首 · 无损 ${counts.real} · 可疑 ${counts.suspect} · 假无损 ${counts.fake} · 未检测 ${counts.unchecked}`)}</p>
          {skipped > 0 ? <p className="muted">{__t("有 {n} 条损坏记录被跳过", { n: skipped })}</p> : null}
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <button className="btn primary" disabled={busy} onClick={() => void run()}>
              {__t("重新检测")}</button>
          ) : null}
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
          <button
            key={f.k}
            className={`chip ${filter === f.k ? "active" : ""}`}
            onClick={() => {
              setFilter(f.k as typeof filter);
              setPage(0);
            }}
          >
            {__t(f.label)}
          </button>
        ))}
      </div>

      {!loading && !rows.length && !loadErr ? <Empty title={__t(filter === "unchecked" ? "所有曲目都检测过了" : "没有符合条件的曲目")} hint={__t("结论由扫描写入；没跑过就先扫描一次。")} /> : null}
      {loadErr ? (
        <p className="muted" title={loadErr}>
          {__t("读取失败，重新进入本页重试。")}{" "}
          <button className="btn tiny ghost" onClick={() => setReload((n) => n + 1)}>
            {__t("重试查询")}
          </button>
        </p>
      ) : null}

      {rows.length ? (
        <div className="rows">
          {rows.map((t) => {
            const level = levelOf(t);
            return (
              <div key={t.id} className="row">
                <div className="row-main">
                  <strong className="ellipsis">{t.title || t.name}</strong>
                  <span className="muted ellipsis">{t.artist || __t("未知")}{" · "}{t.album_name || ""}</span>
                  <span className="muted ellipsis mono">{t.path}</span>
                </div>
                <div className="row-tags">
                  {verdictBadge(level)}
                  {t.lossless?.cutoff_hz && t.lossless.cutoff_hz > 0 ? <span className="muted">{__t(`截止 ${t.lossless.cutoff_hz} Hz`)}</span> : null}
                  {t.lossless?.eff_bits ? <span className="muted">{__t(`有效 ${t.lossless.eff_bits} bit`)}</span> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <button className="btn tiny" onClick={() => setSpectrum({ id: t.id, title: t.title || t.name || t.id })}>
                      {__t("看频谱")}</button>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      ) : null}

      {pages > 1 ? (
        <nav className="pager">
          <button className="btn tiny" disabled={page === 0} onClick={() => setPage((p) => Math.max(0, p - 1))}>
            {__t("上一页")}</button>
          <span className="muted">{__t(`第 ${page + 1} / ${pages} 页`)}</span>
          <button className="btn tiny" disabled={page >= pages - 1} onClick={() => setPage((p) => Math.min(pages - 1, p + 1))}>
            {__t("下一页")}</button>
        </nav>
      ) : null}

      {spectrum ? <SpectrumModal trackId={spectrum.id} title={spectrum.title} onClose={() => setSpectrum(null)} /> : null}
    </section>
  );
}