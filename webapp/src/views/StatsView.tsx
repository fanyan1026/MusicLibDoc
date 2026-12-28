/**
 * 入库统计：总量、状态与问题分布、歌手/歌曲分类/音频格式。
 *
 * 所有聚合均由 /api/library/stats 在服务端按数据版本缓存计算，
 * 前端不再下载并遍历全量曲目；顶部部分数字仍取 /api/status 保持同一口径。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { useLibrary } from "../stores/library";
import { useStatus } from "../stores/status";
import { Empty } from "../components";
import { get, post } from "../api/client";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import { t, trIssue, trText } from "../i18n";

type StatRow = { label: string; n: number; kind?: string };
type IssueRow = { code: string; label: string; n: number; level: string };

type LibraryStatsResp = {
  total?: number;
  categories?: Array<{ label?: string; n?: number }>;
  by_status?: Record<string, number>;
  issues?: Array<{ code?: string; label?: string; level?: string; n?: number }>;
  artists?: Array<{ label?: string; n?: number }>;
  artist_total?: number;
  formats?: Array<{ label?: string; n?: number }>;
  duration?: number;
};

function fmtHours(sec: number) {
  // 按分钟四舍五入后再拆小时/分钟，避免 3570 秒显示成 60m、7199 秒显示成 1h 60m。
  const totalMin = Math.max(0, Math.round((Number(sec) || 0) / 60));
  const h = Math.floor(totalMin / 60);
  const m = totalMin % 60;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

function toRows(list?: Array<{ label?: string; n?: number }>): StatRow[] {
  return (list || []).map((x) => ({ label: String(x.label || ""), n: Number(x.n) || 0 }));
}

function Donut({ segments, center }: { segments: StatRow[]; center: string }) {
  const total = Math.max(1, segments.reduce((s, x) => s + x.n, 0));
  const r = 42;
  const c = 2 * Math.PI * r;
  let acc = 0;
  return (
    <div className="stat-donut-wrap">
      <svg className="stat-donut" viewBox="0 0 110 110" role="img" aria-label={t("ui.stats.status_distribution")}>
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
          {total}
        </text>
        <text x="55" y="67" textAnchor="middle" className="stat-donut-sub">
          {trText(center)}
        </text>
      </svg>
      <div className="stat-legend">
        {segments.map((s) => (
          <div key={s.label} className="stat-legend-row">
            <span className={`stat-dot ${s.kind || ""}`} />
            <span className="stat-legend-label ellipsis" title={trText(s.label)}>
              {trText(s.label)}
            </span>
            <span className="stat-legend-n">{s.n}</span>
            <span className="stat-legend-pct">{`${Math.round((s.n / total) * 100)}%`}</span>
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
          <span className="stat-bar-rank">{i + 1}</span>
          <span className="stat-bar-label ellipsis" title={translateLabel ? trText(r.label) : r.label}>
            {translateLabel ? trText(r.label) : r.label}
          </span>
          <div className="stat-bar-track">
            <div
              className={`stat-bar-fill ${tone} ${r.kind || ""}`}
              style={{ width: `${Math.max(2, (r.n / max) * 100)}%` }}
            />
          </div>
          <span className="stat-bar-n">{r.n}</span>
          {showPct ? <span className="stat-bar-pct">{`${Math.round((r.n / total) * 100)}%`}</span> : null}
        </div>
      ))}
    </div>
  );
}

export default function StatsView() {
  const [fixing, setFixing] = useState(false);
  const fixLock = useRef(false);
  const viewer = useAuth((s) => s.viewer);
  const albums = useLibrary((s) => s.albums);
  const stats = useStatus((s) => s.stats);
  const libRev = useLibrary((s) => s.revision);
  const lang = useUi((s) => s.lang);
  const [data, setData] = useState<LibraryStatsResp | null>(null);
  const [err, setErr] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let alive = true;
    get<LibraryStatsResp>("/api/library/stats")
      .then((r) => {
        if (alive) {
          setData(r);
          setErr("");
        }
      })
      .catch((e) => {
        if (alive) {
          setData(null);
          setErr((e as Error).message);
        }
      });
    return () => {
      alive = false;
    };
  }, [libRev, attempt]);

  const categories = useMemo(
    () => toRows(data?.categories).map((c) => ({ label: trText(c.label), n: c.n })),
    // lang 变化时重新翻译已取回的类别名。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [data, lang],
  );

  const computed = useMemo(() => {
    const byStatus = data?.by_status || {};
    const issues: IssueRow[] = (data?.issues || []).map((i) => ({
      code: String(i.code || ""),
      label: String(i.label || i.code || ""),
      n: Number(i.n) || 0,
      level: String(i.level || "info"),
    }));
    return {
      byStatus,
      issues,
      artists: toRows(data?.artists),
      artistTotal: Number(data?.artist_total) || 0,
      formats: toRows(data?.formats),
      duration: Number(data?.duration) || 0,
      totalTracks: Number(data?.total) || Number(stats.tracks) || 0,
    };
  }, [data, stats.tracks]);

  if (err) {
    return (
      <section className="pane">
        <header className="pane-head">
          <div>
            <h2>{t("ui.common.library_stats")}</h2>
          </div>
        </header>
        <div className="card" role="alert">
          <p className="error">{t("ui.common.read_failed_2", { error: err })}</p>
          <div className="pane-actions">
            <button className="btn" onClick={() => setAttempt((n) => n + 1)}>
              {t("ui.common.retry")}
            </button>
          </div>
        </div>
      </section>
    );
  }

  if (!albums.length && !computed.totalTracks) {
    return (
      <section className="pane">
        <header className="pane-head">
          <div>
            <h2>{t("ui.common.library_stats")}</h2>
            <p className="muted">{t("ui.stats.stats_are_meaningless_for_empty")}</p>
          </div>
        </header>
        <Empty title={t("ui.stats.no_tracks_yet")} hint={t("ui.stats.click_scan_library_in_top")} />
      </section>
    );
  }

  const { byStatus } = computed;
  const statusRows: StatRow[] = [
    { label: t("ui.common.ok"), n: byStatus.ok || 0, kind: "ok" },
    { label: t("ui.common.warning"), n: byStatus.warn || 0, kind: "warn" },
    { label: t("ui.stats.serious_issues"), n: byStatus.bad || 0, kind: "bad" },
    { label: t("ui.stats.notice"), n: byStatus.info || 0, kind: "info" },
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
          <h2>{t("ui.common.library_stats")}</h2>
          <p className="muted">
            {t("ui.stats.tracks_albums", {
              tracks: computed.totalTracks,
              albums: albums.length,
              duration: fmtHours(computed.duration),
            })}
          </p>
        </div>
        <div className="pane-actions">
          {!viewer ? (
            <button
              className="btn"
              disabled={!computed.issues.length || fixing}
              onClick={async () => {
                if (fixLock.current) return;
                if (!window.confirm(t("ui.stats.auto_fix_all_library_tracks"))) return;
                fixLock.current = true;
                setFixing(true);
                try {
                  await post("/api/fix/quick", { codes: computed.issues.map((i) => i.code) });
                  useUi.getState().toastOk("已提交批量修复，进度见任务条");
                } catch (e) {
                  useUi.getState().toastErr((e as Error).message);
                } finally {
                  fixLock.current = false;
                  setFixing(false);
                }
              }}
            >
              {t("ui.common.fix_all_by_issue_type")}
            </button>
          ) : null}
        </div>
      </header>

      <div className="cards stat-cards">
        {[
          { k: t("ui.common.track"), v: stats.tracks ?? computed.totalTracks, sub: `${artistsLabel(computed.artistTotal)}` },
          { k: t("ui.common.album"), v: albums.length, sub: t("ui.stats.albums_in_library") },
          { k: t("ui.stats.duration"), v: fmtHours(computed.duration), sub: t("ui.stats.playback_time") },
          { k: t("ui.common.no_lyrics"), v: stats.missing ?? 0, sub: t("ui.stats.tracks_missing_lyrics") },
          { k: t("ui.common.serious"), v: stats.bad ?? 0, sub: t("ui.stats.tracks_with_serious_issues") },
          { k: t("ui.common.instrumental"), v: stats.instrumental ?? 0, sub: t("ui.stats.marked_as_instrumental") },
        ].map((c) => (
          <div key={c.k} className="card stat-card">
            <span className="card-k">{c.k}</span>
            <strong className="card-v">{c.v}</strong>
            <span className="stat-card-sub">{c.sub}</span>
          </div>
        ))}
      </div>

      <div className="stats-grid">
        <div className="stat-panel">
          <h3 className="section-title">{t("ui.stats.status_distribution")}</h3>
          <Donut segments={statusRows} center={t("ui.common.track")} />
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("ui.stats.song_categories_by_artist_region")}</h3>
          {categories.length ? (
            <Bars rows={categories.slice(0, 10)} tone="accent" />
          ) : (
            <p className="muted">{t("ui.stats.no_category_stats_yet_detect")}</p>
          )}
        </div>
        <div className="stat-panel stat-panel-wide">
          <h3 className="section-title">{t("ui.stats.top_10_issue_types")}</h3>
          {issueRows.length ? (
            <Bars rows={issueRows} tone="issue" />
          ) : (
            <p className="muted">{t("ui.stats.no_issues_found")}</p>
          )}
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("ui.stats.artist_with_most_tracks")}</h3>
          <Bars rows={computed.artists} tone="pink" translateLabel={false} />
        </div>
        <div className="stat-panel">
          <h3 className="section-title">{t("ui.stats.audio_format_distribution")}</h3>
          <Bars rows={computed.formats} tone="blue" />
        </div>
      </div>
    </section>
  );
}

function artistsLabel(n: number) {
  return t("ui.stats.artists", { n });
}