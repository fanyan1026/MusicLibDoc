/**
 * 入库统计：总量、状态与问题分布、歌手/歌曲分类/音频格式。
 *
 * 统计由曲库明细现算，顶部总数直接取 /api/status，保证和顶栏同一口径；
 * 歌曲分类来自 /api/library/stats（按歌手地区/语种聚合）。
 */
import { useEffect, useMemo, useState } from "react";
import { useLibrary } from "../stores/library";
import { useStatus } from "../stores/status";
import { Empty } from "../components";
import { get, post } from "../api/client";
import { useUi } from "../stores/ui";
import { t, trIssue } from "../i18n";
import { t as __t } from "../i18n";

type StatRow = { label: string; n: number; kind?: string };

function fmtHours(sec: number) {
  const h = Math.floor(sec / 3600);
  const m = Math.round((sec - h * 3600) / 60);
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

function Donut({ segments, center }: { segments: StatRow[]; center: string }) {
  const total = Math.max(1, segments.reduce((s, x) => s + x.n, 0));
  const r = 42;
  const c = 2 * Math.PI * r;
  let acc = 0;
  return (
    <div className="stat-donut-wrap">
      <svg className="stat-donut" viewBox="0 0 110 110" role="img" aria-label={t("状态分布")}>
        <circle className="stat-donut-track" cx="55" cy="55" r={r} />
        {segments.map((s) => {
          if (!s.n) return null;
          const frac = s.n / total;
          const dash = `${frac * c} ${c - frac * c}`;
          const offset = -acc * c;
          acc += frac;
          return (
            <circle
              key={s.label}
              className={`stat-donut-seg ${s.kind || ""}`}
              cx="55"
              cy="55"
              r={r}
              strokeDasharray={dash}
              strokeDashoffset={offset}
            />
          );
        })}
        <text x="55" y="52" textAnchor="middle" className="stat-donut-num">
          {__t(total)}
        </text>
        <text x="55" y="67" textAnchor="middle" className="stat-donut-sub">
          {__t(center)}
        </text>
      </svg>
      <div className="stat-legend">
        {segments.map((s) => (
          <div key={s.label} className="stat-legend-row">
            <span className={`stat-dot ${s.kind || ""}`} />
            <span className="stat-legend-label ellipsis" title={__t(s.label)}>
              {__t(s.label)}
            </span>
            <span className="stat-legend-n">{__t(s.n)}</span>
            <span className="stat-legend-pct">{__t(`${Math.round((s.n / total) * 100)}%`)}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

function Bars({ rows, tone = "", showPct = true, translateLabel = true }: { rows: StatRow[]; tone?: string; showPct?: boolean; translateLabel?: boolean }) {
  const total = Math.max(1, rows.reduce((s, r) => s + r.n, 0));
  const max = Math.max(1, ...rows.map((r) => r.n));
  return (
    <div className="stat-bars">
      {rows.map((r, i) => (
        <div key={`${r.label}-${i}`} className="stat-bar-row">
          <span className="stat-bar-rank">{__t(i + 1)}</span>
          <span className="stat-bar-label ellipsis" title={translateLabel ? __t(r.label) : r.label}>
            {translateLabel ? __t(r.label) : r.label}
          </span>
          <div className="stat-bar-track">
            <div
              className={`stat-bar-fill ${tone} ${r.kind || ""}`}
              style={{ width: `${Math.max(2, (r.n / max) * 100)}%` }}
            />
          </div>
          <span className="stat-bar-n">{__t(r.n)}</span>
          {showPct ? <span className="stat-bar-pct">{__t(`${Math.round((r.n / total) * 100)}%`)}</span> : null}
        </div>
      ))}
    </div>
  );
}

export default function StatsView() {
  const trackMap = useLibrary((s) => s.tracks);
  const tracks = useMemo(() => Object.values(trackMap), [trackMap]);
  const albums = useLibrary((s) => s.albums);
  const stats = useStatus((s) => s.stats);
  const libRev = useLibrary((s) => s.revision);
  const lang = useUi((s) => s.lang);
  const [rawCategories, setRawCategories] = useState<StatRow[]>([]);
  const categories = useMemo(
    () => rawCategories.map((c) => ({ label: t(c.label), n: c.n })),
    // lang 变化时重新翻译已取回的类别名。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [rawCategories, lang],
  );

  useEffect(() => {
    let alive = true;
    get<{ categories?: Array<{ label?: string; n?: number }> }>("/api/library/stats")
      .then((r) => {
        if (!alive) return;
        setRawCategories((r.categories || []).map((c) => ({ label: String(c.label || ""), n: Number(c.n) || 0 })));
      })
      .catch(() => {
        if (alive) setRawCategories([]);
      });
    return () => {
      alive = false;
    };
  }, [libRev]);

  const computed = useMemo(() => {
    const byStatus = { bad: 0, warn: 0, info: 0, ok: 0 } as Record<string, number>;
    const issues = new Map<string, { code: string; label: string; n: number; level: string }>();
    const artists = new Map<string, number>();
    const formats = new Map<string, number>();
    let duration = 0;
    tracks.forEach((t) => {
      const st = t.status || "ok";
      byStatus[st] = (byStatus[st] || 0) + 1;
      (t.issues || []).forEach((i) => {
        const cur = issues.get(i.code) || { code: i.code, label: trIssue(i), n: 0, level: i.level || "info" };
        cur.n += 1;
        issues.set(i.code, cur);
      });
      artists.set(t.artist || "未知", (artists.get(t.artist || "未知") || 0) + 1);
      duration += Number(t.duration) || 0;
      const raw = (t.path || t.name || "").split("?")[0];
      const ext = raw.includes(".") ? raw.slice(raw.lastIndexOf(".") + 1).toLowerCase() : "";
      const fmt = ext ? ext.toUpperCase() : "未知";
      formats.set(fmt, (formats.get(fmt) || 0) + 1);
    });
    const top = (m: Map<string, number>, n = 10, labelMap?: (s: string) => string) =>
      Array.from(m, ([label, v]) => ({ label: labelMap ? labelMap(label) : label, n: v }))
        .sort((a, b) => b.n - a.n)
        .slice(0, n);
    return {
      byStatus,
      issues: Array.from(issues.values()).sort((a, b) => b.n - a.n),
      artists: top(artists),
      artistTotal: artists.size,
      formats: top(formats, 8),
      duration,
    };
  }, [tracks]);

  if (!albums.length && !tracks.length) {
    return (
      <section className="pane">
        <header className="pane-head">
          <div>
            <h2>{t("入库统计")}</h2>
            <p className="muted">{t("曲库为空时的统计没有意义，先去扫描。")}</p>
          </div>
        </header>
        <Empty title={t("还没有曲目")} hint={t("点顶栏「扫描音乐库」，或去「设置面板」填音乐库路径。")} />
      </section>
    );
  }

  const { byStatus } = computed;
  const statusRows: StatRow[] = [
    { label: t("正常"), n: byStatus.ok || 0, kind: "ok" },
    { label: t("警告"), n: byStatus.warn || 0, kind: "warn" },
    { label: t("严重问题"), n: byStatus.bad || 0, kind: "bad" },
    { label: t("提示"), n: byStatus.info || 0, kind: "info" },
  ];
  const issueRows: StatRow[] = computed.issues.slice(0, 10).map((i) => ({
    label: trIssue({ code: i.code, label: i.label }),
    n: i.n,
    kind: i.level === "high" ? "bad" : i.level === "major" ? "warn" : "info",
  }));

  return (
    <section className="pane stats-pane">
      <header className="pane-head">
        <div>
          <h2>{t("入库统计")}</h2>
          <p className="muted">{__t(`${tracks.length} 首 · ${albums.length} 张专辑 · ${fmtHours(computed.duration)}`)}</p>
        </div>
        <div className="pane-actions">
          <button
            className="btn"
            disabled={!computed.issues.length}
            onClick={async () => {
              if (!window.confirm(t("对全库中命中这些问题的曲目执行自动修复？会原地写歌词与标签。"))) return;
              try {
                await post("/api/fix/quick", { codes: computed.issues.map((i) => i.code) });
                useUi.getState().toastOk("已提交批量修复，进度见任务条");
              } catch (e) {
                useUi.getState().toastErr((e as Error).message);
              }
            }}
          >
            {t("按问题类型批量修复")}
          </button>
        </div>
      </header>

      <div className="cards stat-cards">
        {[
          { k: t("曲目"), v: stats.tracks ?? tracks.length, sub: `${artistsLabel(computed.artistTotal)}` },
          { k: t("专辑"), v: albums.length, sub: t("已入库专辑") },
          { k: t("总时长"), v: fmtHours(computed.duration), sub: t("累计播放时长") },
          { k: t("缺歌词"), v: stats.missing ?? 0, sub: t("待补歌词曲目") },
          { k: t("严重"), v: stats.bad ?? 0, sub: t("严重问题曲目") },
          { k: t("纯音乐"), v: stats.instrumental ?? 0, sub: t("已标记纯音乐") },
        ].map((c) => (
          <div key={c.k} className="card stat-card">
            <span className="card-k">{__t(c.k)}</span>
            <strong className="card-v">{__t(c.v)}</strong>
            <span className="stat-card-sub">{__t(c.sub)}</span>
          </div>
        ))}
      </div>

      <div className="stats-grid">
        <div className="stat-panel">
          <h3 className="section-title">{t("状态分布")}</h3>
          <Donut segments={statusRows} center={t("曲目")} />
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("歌曲分类（按歌手地区）")}</h3>
          {categories.length ? (
            <Bars rows={categories.slice(0, 10)} tone="accent" />
          ) : (
            <p className="muted">{t("暂时没有分类统计，先识别歌手地区或手工归类。")}</p>
          )}
        </div>
        <div className="stat-panel stat-panel-wide">
          <h3 className="section-title">{t("问题类型 Top 10")}</h3>
          {issueRows.length ? (
            <Bars rows={issueRows} tone="issue" />
          ) : (
            <p className="muted">{t("没有发现问题。")}</p>
          )}
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("曲目最多的歌手")}</h3>
          <Bars rows={computed.artists} tone="pink" translateLabel={false} />
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("音频格式分布")}</h3>
          <Bars rows={computed.formats} tone="blue" />
        </div>
      </div>
    </section>
  );
}

function artistsLabel(n: number) {
  return t("{n} 位歌手", { n });
}