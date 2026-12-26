/**
 * 专辑/曲目的只读与手动入口。
 *
 * 1. 选版本：/api/album/versions 检索平台版本，挑一张只建映射（/api/album/name）；
 * 2. 刮削预览：/api/album/tag/preview 看平台给的曲序与标题，写入走 tags/edit；
 * 3. 预览歌词：/api/preview 只读原文与编码。
 */
import { useEffect, useState } from "react";
import { get, post } from "../api/client";
import { Badge, Modal, useJob } from "../components";
import { useUi } from "../stores/ui";
import type { Album, Job, Track } from "../api/types";
import { t as __t } from "../i18n";
import { partialTagMessage } from "./album/common";

type Row = Record<string, unknown>;
const s = (v: unknown) => (v == null ? "" : String(v));
const n = (v: unknown) => Number(v) || 0;

/**
 * 手动匹配专辑：GET /api/album/versions 起后台任务 → 弹窗里给「专辑名 / 歌手 / 平台 + 手动查询」
 * 三个输入，查不到就改名再查 → 点「用这个」POST /api/album/name（download:false）只写平台映射，
 * 不进歌词预览。
 */
export function AlbumVersionPicker({ album, onClose, onDone }: { album: Album; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(album.name || "");
  const [artist, setArtist] = useState(album.artist || "");
  const [plat, setPlat] = useState("all");
  const [choices, setChoices] = useState<Row[]>([]);
  const [jobId, setJobId] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const job = useJob(jobId);
  const { job: liveJob } = job;
  const summary = ((liveJob?.summary || {}) as Row);
  const versions = (summary.versions as Row[]) || [];
  const localCount = n(summary.local_count);
  const summaryError = s(summary.error);
  const running = !!liveJob && (liveJob.status === "running" || liveJob.status === "queued");

  // 平台下拉只放「有专辑能力且启用中」的源，注册表新增平台时这里自动多一项。
  useEffect(() => {
    let cancelled = false;
    get<Row>("/api/sources")
      .then((d) => {
        if (cancelled) return;
        const list = (d.list as Row[]) || [];
        setChoices(list.filter((x) => ((x.caps as Row) || {}).album === true && x.enabled !== false));
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  /** 起一次版本查询任务；album_name / artist 留空时后端回落到真实标签。 */
  const query = (nm: string, ar: string, pf: string) => {
    const body: Row = { album_id: album.id };
    if (nm.trim()) body.album_name = nm.trim();
    if (ar.trim()) body.artist = ar.trim();
    if (pf && pf !== "all") body.platforms = pf;
    setError("");
    setJobId(null);
    // 起后台任务走 POST：GET 版本接口能被 <img src> 触发，后端已只放行 POST。
    post<Job>("/api/album/versions", body)
      .then((j) => setJobId(j.id))
      .catch((e) => setError((e as Error).message));
  };

  useEffect(() => {
    query(album.name || "", album.artist || "", "all");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [album.id]);

  // 后端把「专辑不在曲库」这类原因写在 summary.error 里，任务本身仍是 done。
  useEffect(() => {
    if (summaryError) setError(summaryError);
  }, [summaryError]);

  const use = async (v: Row) => {
    setBusy(s(v.id));
    try {
      await post("/api/album/name", {
        album_id: album.id,
        name: s(v.name),
        artist: s(v.artist),
        year: n(v.year) || undefined,
        source: s(v.source),
        album_meta_id: s(v.id),
        id: s(v.id),
        tracks_total: n(v.tracks_total) || undefined,
        songs: v.songs || [],
        songs_meta: v.songs_meta || [],
        score: v.score,
        title_rate: v.title_rate,
        download: false,
      });
      useUi.getState().toastOk(`已匹配为「${s(v.name)}」，只建映射，没下载歌词`);
      onDone();
      onClose();
    } catch (e) {
      useUi.getState().toastErr(`采用版本失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  const go = () => query(name, artist, plat);
  return (
    <Modal
      title={__t("手动匹配专辑")}
      subtitle={__t("{album} · 本地 {n} 首 · 选定后只建立平台映射", { album: album.name, n: n(album.stats?.tracks) })}
      onClose={onClose}
    >
      {error ? <p className="error">{__t(error)}</p> : null}
      <p className="muted">{__t("名字不对、或平台上换了名字？改下面两个框，再点「手动查询」（留空 = 用本地标签里的名字）。")}</p>
      <div className="row-inline wrap">
        <input
          className="input"
          placeholder={__t("专辑名")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") go();
          }}
        />
        <input
          className="input"
          placeholder={__t("歌手")}
          value={artist}
          onChange={(e) => setArtist(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") go();
          }}
        />
        <select className="input" value={plat} onChange={(e) => setPlat(e.target.value)}>
          <option value="all">{__t("全部平台都查")}</option>
          {choices.map((p) => (
            <option key={s(p.name)} value={s(p.name)}>
              {__t(s(p.label) || s(p.name))}
            </option>
          ))}
        </select>
        <button className="btn primary match-query" onClick={go}>
          {__t("手动查询")}</button>
      </div>
      {running ? <p className="muted">{__t("正在多平台检索版本…（平台慢时可能要十几秒）")}</p> : null}
      {!running && !versions.length && !error ? (
        <p className="muted">{__t("平台没有返回可用版本；多半是专辑名/歌手与平台不一致，改上面两个框再点「手动查询」。")}</p>
      ) : null}
      {versions.length ? (
        <div className="pv-tracks">
          {versions.map((v, i) => {
            const rate = Math.round(n(v.title_rate) * 100);
            const total = n(v.tracks_total);
            return (
              <div key={`${s(v.source)}-${s(v.id)}-${i}`} className="cand-row">
                <div className="cand-main">
                  <div className="row-inline wrap">
                    <strong className="ellipsis">{s(v.name)}</strong>
                    {s(v.year) && n(v.year) > 0 ? <Badge kind="muted">{s(v.year)}</Badge> : null}
                    <Badge kind="info">{__t(s(v.source))}</Badge>
                  </div>
                  <p className="muted ellipsis">
                    {__t("{artist} · 平台 {total} 首 / 本地 {local} 首 · 曲名命中 {hits}（{rate}%）· 评分 {score}", { artist: s(v.artist), total, local: localCount, hits: n(v.title_hits), rate, score: n(v.score) })}
                  </p>
                </div>
                <button className="btn tiny primary" disabled={!!busy} onClick={() => void use(v)}>
                  {__t("用这个")}</button>
              </div>
            );
          })}
        </div>
      ) : null}
      <p className="muted">{__t("「用这个」只改平台专辑映射与专辑名；歌词仍要回列表点「下载歌词」。关掉弹窗不影响已选版本。")}</p>
    </Modal>
  );
}

/** 刮削预览：逐首看建议曲序/标题，确认无误再整张写入。 */
export function AlbumScrapePreview({ album, onClose, onDone }: { album: Album; onClose: () => void; onDone: () => void }) {
  const [data, setData] = useState<Row | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  useEffect(() => {
    let cancelled = false;
    get<Row>(`/api/album/tag/preview?album_id=${encodeURIComponent(album.id)}`)
      .then((d) => {
        if (!cancelled) setData(d);
      })
      .catch((e) => {
        if (!cancelled) setError((e as Error).message);
      });
    return () => {
      cancelled = true;
    };
  }, [album.id]);

  const meta = (data?.album as Row) || {};
  const views = (data?.tracks as Row[]) || [];
  const matched = !!data?.matched;

  const items = views
    .map((v) => {
      const sugNo = n(v.suggest_no);
      return { id: s(v.id), title: s(v.suggest_title), track: sugNo > 0 ? String(sugNo) : "" };
    })
    .filter((x) => x.id && (x.title || x.track));

  const write = async () => {
    if (!items.length) {
      useUi.getState().toastWarn("预览里没有可写入的曲序或标题建议");
      return;
    }
    setBusy("write");
    try {
      // 逐首建议通过 items 提交（每首的标题/曲序不同），不能用公共 title/track 套整张。
      const res = await post<Row>("/api/tracks/tags/edit", {
        dir: album.dir,
        ids: views.map((v) => s(v.id)),
        items,
        dry_run: false,
      });
      const failed = Array.isArray(res.failed) ? (res.failed as unknown[]).map((x) => s(x)) : [];
      const changed = n(res.changed);
      if (res.partial) {
        useUi.getState().toastErr(__t(partialTagMessage(changed, failed)));
        onDone();
        return;
      }
      if (failed.length) {
        useUi.getState().toastErr(`部分写入失败：${failed.join("；")}`);
        onDone();
        return;
      }
      if (!changed) {
        useUi.getState().toastWarn("预览建议与现有标签一致，无需写入");
        onClose();
        return;
      }
      useUi.getState().toastOk(`已按预览写入 ${changed} 首`);
      onDone();
      onClose();
    } catch (e) {
      useUi.getState().toastErr(`写入失败：${(e as Error).message}`);
    } finally {
      setBusy("");
    }
  };

  return (
    <Modal
      title={__t("刮削预览")}
      subtitle={album.dir}
      onClose={onClose}
      footer={
        <>
          <button className="btn ghost" onClick={onClose}>
            {__t("关闭")}</button>
          <button
            className="btn primary"
            disabled={!matched || !items.length || !!busy}
            onClick={() => void write()}
            title={__t(matched ? "按预览把曲序与标题写回这张专辑" : "没有平台曲目表，写不了")}
          >
            {__t("按预览写入")}</button>
        </>
      }
    >
      {error ? <p className="error">{__t(error)}</p> : null}
      {!data && !error ? <p className="muted">{__t("正在读取平台曲目表…")}</p> : null}
      {data ? (
        <>
          <p>
            <Badge kind={matched ? "ok" : "warn"}>{__t(matched ? `平台曲目表（${s(data.kind)}）` : "平台没有曲目表")}</Badge>{" "}
            <span className="muted">{s(meta.name) || album.name}{" · "}{s(meta.artist) || album.artist}</span>
          </p>
          <div className="pv-tracks">
            <div className="pv-tracks-head">
              <b>{__t(`${views.length} 首`)}</b>
              <span className="muted">{__t("「→」右边是建议值，写入前请核对")}</span>
            </div>
            <div className="pv-track-scroll">
              {views.map((v, i) => {
                const sugNo = n(v.suggest_no);
                const sugTitle = s(v.suggest_title);
                const changed =
                  (sugNo && sugNo !== n(v.track_no)) || (sugTitle && sugTitle !== s(v.title));
                return (
                  <div key={`${s(v.id)}-${i}`} className={`cand-row${changed ? " on" : ""}`}>
                    <div className="cand-main">
                      <span className="mono">{s(v.track_no) || "-"}{" → "}{sugNo || "-"}</span>
                      <p className="ellipsis" title={s(v.name)}>
                        {s(v.title) || s(v.name)}
                        {sugTitle && sugTitle !== s(v.title) ? <span className="muted">{` → ${sugTitle}`}</span> : null}
                      </p>
                    </div>
                    {s(v.match) ? <Badge kind="muted">{__t(s(v.match))}</Badge> : null}
                  </div>
                );
              })}
            </div>
          </div>
        </>
      ) : null}
    </Modal>
  );
}

/** 预览歌词：只读原文、编码与是否需要转码，不改文件。 */
export function LyricPreviewModal({ track, onClose }: { track: Track; onClose: () => void }) {
  const [data, setData] = useState<Row | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    get<Row>(`/api/preview?track_id=${encodeURIComponent(track.id)}`)
      .then((d) => {
        if (!cancelled) setData(d);
      })
      .catch((e) => {
        if (!cancelled) setError((e as Error).message);
      });
    return () => {
      cancelled = true;
    };
  }, [track.id]);

  const info = (data?.lrc_info as Row) || {};
  const text = s(data?.lrc);
  return (
    <Modal title={__t("预览歌词")} subtitle={track.name || track.title || track.id} onClose={onClose}>
      {error ? <p className="error">{__t(error)}</p> : null}
      {!data && !error ? <p className="muted">{__t("正在读取歌词…")}</p> : null}
      {data ? (
        <>
          <p className="muted">
            {__t("编码 {enc}", { enc: s(info.encoding) || __t("未知") })}
            {__t(info.needs_convert ? " · 需要转码" : " · 编码正常")}
            {__t(text ? ` · ${text.split("\n").length} 行` : "")}
          </p>
          {text ? (
            <textarea className="input mono" rows={16} readOnly value={text} spellCheck={false} />
          ) : (
            <p className="muted">{__t("这首没有同名 .lrc。先去「智能匹配」或「下载歌词」拿一份。")}</p>
          )}
        </>
      ) : null}
    </Modal>
  );
}

