/**
 * 歌手归类面板：地区分配表（自动识别 + 手工归类 + 忘记）与别名建议。
 *
 * 兜底 UI 里有、React 重写时缺失：这两个入口直接决定「新艺人的歌会落到哪个
 * 目录」以及「中英文两种写法的同一位歌手会不会裂成两张卡」。
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { get, post } from "../../api/client";
import { useJob } from "../../components";
import { useUi } from "../../stores/ui";
import { useAuth } from "../../stores/auth";
import type { Job } from "../../api/types";
import { t, trText } from "../../i18n";

const s = (v: unknown) => (v == null ? "" : String(v));

type Row = Record<string, unknown>;
type Cat = { dir?: string; name?: string };
type RegionItem = {
  key?: string;
  name?: string;
  code?: string;
  area?: string;
  category?: string;
  base?: string;
  manual?: boolean;
  source?: string;
  fallback?: boolean;
};

/** 地区分配表：识别一次，然后逐行手工归类或 forgetting，写回 config.organize.regions.manual。 */
export function RegionsPanel() {
  const viewer = useAuth((s) => s.viewer);
  const [data, setData] = useState<Row | null>(null);
  const [cats, setCats] = useState<Cat[]>([]);
  const [busy, setBusy] = useState("");
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [onlyUnmapped, setOnlyUnmapped] = useState(false);
  // 多次刷新（保存后回读、点刷新）可能乱序返回，只接受最后一次请求的结果。
  const loadSeq = useRef(0);

  const load = async () => {
    const seq = ++loadSeq.current;
    try {
      const r = await get<Row>("/api/artist-regions");
      if (seq !== loadSeq.current) return;
      setData(r);
      setCats((r.cats as Cat[]) || []);
    } catch (e) {
      if (seq === loadSeq.current) useUi.getState().toastErr((e as Error).message);
    }
  };

  const dropDraft = (name: string) => {
    setDraft((x) => {
      if (!(name in x)) return x;
      const next = { ...x };
      delete next[name];
      return next;
    });
  };

  useEffect(() => {
    void load();
  }, []);

  const items = ((data?.items as RegionItem[]) || []).filter((it) => (onlyUnmapped ? !it.category || it.fallback : true));

  const check = async (force = false) => {
    setBusy(force ? "force" : "check");
    try {
      await post("/api/artist-regions/check", { force });
      useUi.getState().toastOk(force ? "已开始联网重查内置/未识别歌手，进度见任务条" : "已开始识别歌手地区，进度见任务条");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const sourceBadge = (it: RegionItem) => {
    if (it.manual) return { cls: "badge-info", text: "手工" };
    if (it.source === "musicbrainz" && it.code) return { cls: "badge-ok", text: "联网" };
    if (it.source === "musicbrainz-miss") return { cls: "badge-muted", text: "联网未识别·保留内置" };
    if (it.source === "musicbrainz") return { cls: "badge-muted", text: "联网未识别" };
    if (it.source === "local") return { cls: "badge-muted", text: "内置" };
    return null;
  };

  const manual = async (name: string, category: string) => {
    if (!name) return;
    setBusy(`m-${name}`);
    try {
      await post("/api/artist-regions/manual", { artist: name, category });
      useUi.getState().toastOk(
        category ? t("ui.settings_regions_panel.assigned_to", { category: trText(category) }) : t("ui.settings_regions_panel.restored_to_automatic_detection"),
      );
      await load();
      dropDraft(name);
    } catch (e) {
      // 保存失败必须丢掉本地草稿值，让下拉回滚到服务端实际状态。
      useUi.getState().toastErr((e as Error).message);
      dropDraft(name);
    } finally {
      setBusy("");
    }
  };

  const forget = async (name: string) => {
    if (!window.confirm(t("ui.settings_regions_panel.remove_from_region_cache_next", { name }))) return;
    setBusy(`f-${name}`);
    try {
      await post("/api/artist-regions/forget", { artist: name });
      useUi.getState().toastOk(t("ui.settings_regions_panel.removed_from_cache"));
      dropDraft(name);
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  return (
    <div className="panel-actions">
      <p className="muted">
        {data
          ? t("ui.settings_regions_panel.showing_online_manual_unresolved_kept", {
              total: Number(data.total) || 0,
              online: Number(data.online) || 0,
              manual: Number(data.manual) || 0,
              miss: (Number(data.onlineMiss) || 0) + (Number(data.builtinMiss) || 0),
              fallback: Number(data.fallback) || 0,
              builtin: Number(data.builtin) || 0,
              default: trText(s(data.default)),
            })
          : t("ui.settings_regions_panel.loading_region_cache")}
      </p>
      <div className="row-inline wrap">
        {!viewer ? (
          <>
            <button className="btn ghost" disabled={!!busy} onClick={() => void check(false)} title={t("ui.settings_regions_panel.only_query_artists_without_cached")}>
              {t("ui.settings_regions_panel.detect_artist_regions")}</button>
            <button className="btn ghost" disabled={!!busy} onClick={() => void check(true)} title={t("ui.settings_regions_panel.recheck_built_in_list_and")}>
              {t("ui.settings_regions_panel.recheck_built_ins_online")}</button>
          </>
        ) : null}
        <button className="btn ghost" disabled={!!busy} onClick={() => void load()}>
          {t("ui.settings_regions_panel.refresh_table")}</button>
        <label className="check">
          <input type="checkbox" checked={onlyUnmapped} onChange={(e) => setOnlyUnmapped(e.target.checked)} />
          {t("ui.settings_regions_panel.unclassified_fallback_only")}</label>
      </div>
      {data?.truncated ? <p className="muted">{t("ui.settings_regions_panel.table_shows_only_first_500")}</p> : null}
      {items.length ? (
        <table className="table compact">
          <thead>
            <tr>
              <th>{t("ui.common.artist")}</th>
              <th>{t("ui.settings_regions_panel.country_region")}</th>
              <th>{t("ui.settings_regions_panel.current_group")}</th>
              <th>{t("ui.settings_regions_panel.manual_override")}</th>
            </tr>
          </thead>
          <tbody>
            {items.slice(0, 200).map((it, i) => {
              const name = s(it.name) || s(it.key);
              // 下拉值使用标准类别名（与后端返回的 base 同口径）；目录映射由后端落位时处理。
              const val = draft[name] ?? (it.manual ? s(it.base) : "");
              const badge = sourceBadge(it);
              return (
                <tr key={`${s(it.key)}-${i}`}>
                  <td className="ellipsis" title={name}>
                    {name}
                    {badge ? <span className={`badge ${badge.cls}`}>{trText(badge.text)}</span> : null}
                    {it.fallback ? <span className="badge badge-muted">{t("ui.settings_regions_panel.fallback")}</span> : null}
                  </td>
                  <td className="mono">{s(it.code) || s(it.area) || "—"}</td>
                  <td>{s(it.category) ? trText(s(it.category)) : <span className="muted">{t("ui.settings_regions_panel.unclassified")}</span>}</td>
                  <td>
                    <div className="row-inline wrap">
                      <select
                        className="input tiny-select"
                        value={val}
                        disabled={viewer}
                        onChange={(e) => {
                          setDraft((x) => ({ ...x, [name]: e.target.value }));
                          void manual(name, e.target.value);
                        }}
                      >
                        <option value="">{t("ui.settings_regions_panel.auto_detect")}</option>
                        {cats.map((c) => (
                          <option key={s(c.name) || s(c.dir)} value={s(c.name) || s(c.dir)}>
                            {trText(s(c.name) || s(c.dir))}
                          </option>
                        ))}
                      </select>
                      <button className="btn tiny ghost" disabled={!!busy} hidden={viewer} onClick={() => void forget(name)} title={t("ui.settings_regions_panel.delete_cache_and_re_query")}>
                        {t("ui.settings_regions_panel.forget")}</button>
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      ) : (
        <p className="muted">{t(onlyUnmapped ? "ui.settings_regions_panel.no_unclassified_or_fallback_artists" : "ui.settings_regions_panel.no_results_yet_click_detect")}</p>
      )}
      <p className="muted">{t("ui.settings_regions_panel.default_detection_only_queries_unknown")}</p>
    </div>
  );
}

/** 别名建议：联网查一次，结果按「本地写法 = 主名」给出，一键追加到别名清单。 */
export function AliasSuggestPanel({ onApply }: { onApply: (lines: string[]) => void }) {
  const viewer = useAuth((s) => s.viewer);
  const [jobId, setJobId] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const job = useJob(jobId);
  const summary = ((job.job?.summary || {}) as Row);
  const groups = (summary.groups as Array<Row>) || [];
  const lines = useMemo(() => {
    const out: string[] = [];
    groups.forEach((g) => {
      ((g.lines as unknown[]) || []).forEach((l) => out.push(s(l)));
    });
    return out.filter(Boolean);
  }, [groups]);

  const start = async () => {
    setBusy(true);
    try {
      const j = await post<Job>("/api/artist-aliases/suggest", {});
      setJobId(j.id);
      useUi.getState().toastOk("已开始联网查询歌手别名，进度见任务条");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={busy} hidden={viewer} onClick={() => void start()}>
          {t(busy ? "ui.settings_regions_panel.submitted" : "ui.settings_regions_panel.look_up_aliases")}
        </button>
        {lines.length && !viewer ? (
          <button
            className="btn"
            onClick={() => {
              onApply(lines);
              useUi.getState().toastOk(`已追加 ${lines.length} 条到别名清单，记得点「保存」`);
            }}
          >
            {t("ui.settings_regions_panel.append_entries_to_alias_list", { lines: lines.length })}
          </button>
        ) : null}
        {job.job ? <span className="badge badge-muted">{trText(`${s(job.job.status)}${job.job.message ? ` · ${s(job.job.message)}` : ""}`)}</span> : null}
      </div>
      {summary.note ? <p className="muted">{trText(s(summary.note))}</p> : null}
      {lines.length ? (
        <ul className="mini-list mono">
          {lines.slice(0, 60).map((l, i) => (
            <li key={`${l}-${i}`} className="ellipsis" title={l}>
              {l}
            </li>
          ))}
          {lines.length > 60 ? <li className="muted">{t("ui.settings_regions_panel.and_more", { n: lines.length - 60 })}</li> : null}
        </ul>
      ) : (
        <p className="muted">{t("ui.settings_regions_panel.suggested_format_is_alias_primary")}</p>
      )}
    </div>
  );
}
