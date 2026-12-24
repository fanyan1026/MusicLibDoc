/**
 * 专辑详情：曲目清单 + 单曲/整张的深度操作。
 *
 * 所有重活（候选检索、整张预览、批量修复）都是后台任务：接口只回 job 快照，
 * 这里轮询 /api/job 等结果，避免长请求被反代掐断。写操作都带 dry_run 预览路径，
 * 用户点第二次确认才真正落盘。
 *
 * 三个编辑弹窗与歌词对比/下载弹窗已拆到 ./album/ 下各自成文件，这里只留详情页骨架与状态徽标。
 */
import { useState } from "react";
import { get, post } from "../api/client";
import { ActionStrip, AlbumCover, Badge, Modal, SpectrumModal, TrackAudition, useAsync } from "../components";
import { AlbumScrapePreview, AlbumVersionPicker, LyricPreviewModal } from "./AlbumExtra";
import { trackMenuItems } from "../trackActions";
import { useUi } from "../stores/ui";
import { useLibrary } from "../stores/library";
import { useAuth } from "../stores/auth";
import type { Album, Track } from "../api/types";
import { n, s, type Row } from "./album/common";
import { LyricEditor } from "./album/LyricEditor";
import { CandidatePicker } from "./album/CandidatePicker";
import { TagEditor } from "./album/TagEditor";
import { AlbumTagEditor } from "./album/AlbumTagEditor";
import { AlbumPreviewModal } from "./album/AlbumPreviewModal";
import { t, trIssue } from "../i18n";
import { t as __t } from "../i18n";

export default function AlbumDetail({ id, onClose }: { id: string; onClose: () => void }) {
  // 只读访客：不展示任何改标签/匹配/修复/写入入口，后端仍兜底拦截。
  const viewer = useAuth((s) => s.viewer);
  // 曲库刷新（含后台任务结束后的统一失效）会递增 revision，详情随之重取。
  const libRev = useLibrary((s) => s.revision);
  const { data, error, loading, reload } = useAsync<{ album: Album }>(
    () => get(`/api/library/album?id=${encodeURIComponent(id)}`),
    [id, libRev],
  );
  const album = data?.album;
  const tracks = (album?.tracks as unknown as Track[]) || [];
  // 匹配状态只看平台的 state / platform_id：未匹配的专辑不该出现「解除匹配」。
  const matched = !!album && (album.state === "auto" || album.state === "auto_version" || !!album.platform_id);
  const [playing, setPlaying] = useState<string | null>(null);
  const [spectrum, setSpectrum] = useState<{ id: string; title: string } | null>(null);
  const [lyricTrack, setLyricTrack] = useState<Track | null>(null);
  const [candTrack, setCandTrack] = useState<Track | null>(null);
  const [tagTrack, setTagTrack] = useState<Track | null>(null);
  const [previewTrack, setPreviewTrack] = useState<Track | null>(null);
  const [tagAlbum, setTagAlbum] = useState(false);
  const [preview, setPreview] = useState(false);
  const [scrapePreview, setScrapePreview] = useState(false);
  // 匹配专辑一律走手动匹配弹窗：可改专辑名/歌手/平台再查，只建映射。
  const [matchOpen, setMatchOpen] = useState(false);

  const act = async (path: string, body: Row, ok: string) => {
    try {
      await post(path, body);
      useUi.getState().toastOk(ok);
      await reload();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  const quickFixAlbum = async () => {
    try {
      await post("/api/fix/quick", { album_ids: [id] });
      useUi.getState().toastOk("已提交整张修复，进度见任务条");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  const matchAlbum = async () => {
    setMatchOpen(true);
  };

  const unmatched = async () => {
    if (!window.confirm(t("解除这张专辑的匹配？只清匹配信息，不动文件与标签。"))) return;
    await act("/api/album/unmatch", { album_id: id }, "已解除匹配");
  };

  return (
    <Modal
      title={album?.name || __t("专辑")}
      subtitle={album ? `${album.artist} · ${album.dir || ""}` : ""}
      onClose={onClose}
      footer={
        album && !viewer ? (
          <>
            {matched ? (
              <button className="btn ghost" onClick={() => void unmatched()} title={__t("只清匹配信息，不动文件与标签")}>
                {__t("解除匹配")}</button>
            ) : null}
            <button
              className="btn ghost"
              onClick={() => void matchAlbum()}
              title={__t("和封面下的按钮同一套逻辑：手动检索平台并建立映射，只建映射、不下载歌词")}
            >
              {__t(matched ? "重新匹配专辑" : "匹配专辑")}
            </button>
            <button className="btn ghost" onClick={() => setTagAlbum(true)}>
              {__t("编辑专辑信息")}</button>
            <button
              className="btn ghost"
              onClick={() => setScrapePreview(true)}
              title={__t("看平台给的专辑名与逐首曲序/标题，再决定要不要写入")}
            >
              {__t("刮削预览")}</button>
            <button
              className="btn ghost"
              disabled={!matched}
              onClick={() => setPreview(true)}
              title={__t(matched ? "打开即检索，本地与平台歌词并排对比" : "先匹配平台专辑")}
            >
              {__t("歌词对比")}</button>
            <button className="btn" onClick={() => void quickFixAlbum()}>
              {__t("整张修复")}</button>
          </>
        ) : null
      }
    >
      {loading ? <p className="muted">{__t("正在读取曲目…")}</p> : null}
      {error ? <p className="error">{__t(error)}</p> : null}
      {album ? (
        <>
          <div className="detail-head">
            {album.cover ? <AlbumCover src={album.cover} alt={album.name} className="detail-cover" /> : <span className="detail-cover cover-placeholder">♪</span>}
            <div>
              <p>
                {__t(stateBadge(album))} <span className="muted">{__t(`${album.stats?.tracks || 0} 首`)}</span>
              </p>
              <p className="muted ellipsis" title={album.dir}>
                {album.dir}
              </p>
            </div>
          </div>

          <div className="track-list">
            {tracks.length ? (
              tracks.map((t) => {
                const rec = t as unknown as Row;
                // 专辑详情接口的曲目不带 lrc_path，只给 lrc_lines / lrc_name，
                // 所以「有没有歌词」要看行数或文件名，不能只看 lrc_path。
                const lrcLines = n(rec.lrc_lines);
                const lrcName = s(rec.lrc_name);
                const hasLrc = lrcLines > 0 || !!s(rec.lrc_path) || !!lrcName;
                return (
                  <div key={t.id} className="track-row">
                    <span className="track-no">{t.track_no || "-"}</span>
                    <div className="track-main">
                      <strong className="ellipsis">{t.title || t.name}</strong>
                      <span className="muted ellipsis">
                        {__t(t.instrumental ? "纯音乐" : hasLrc ? "有歌词" : "无歌词")}
                        {__t(hasLrc && lrcLines ? ` · ${lrcLines} 行` : "")}
                        {s(rec.lrc_encoding) ? ` · ${s(rec.lrc_encoding)}` : ""}
                      </span>
                    </div>
                    <div className="row-tags">
                      {(t.issues || []).slice(0, 2).map((i) => (
                        <Badge key={i.code} kind={i.level === "high" ? "bad" : "warn"}>
                          {trIssue(i)}
                        </Badge>
                      ))}
                    </div>
                    <div className="track-actions">
                      <ActionStrip
                        items={[
                          ...(viewer
                            ? []
                            : [
                                {
                                  label: "智能匹配",
                                  onSelect: () => setCandTrack(t),
                                  hint: "多源检索并评估歌词，命中后写入",
                                },
                                {
                                  label: "编辑歌词",
                                  onSelect: () => setLyricTrack(t),
                                  hint: "编辑这首歌的 .lrc 并保存",
                                },
                                {
                                  label: "编辑标签",
                                  onSelect: () => setTagTrack(t),
                                  hint: "只改这一首标题/演唱者/专辑/轨号",
                                },
                                {
                                  label: "频谱",
                                  onSelect: () => setSpectrum({ id: t.id, title: t.title || t.name || t.id }),
                                  hint: "查看频谱，判断真假无损；只读",
                                },
                              ]),
                          {
                            label: playing === t.id ? "停止试听" : "试听核对",
                            onSelect: () => setPlaying(playing === t.id ? null : t.id),
                            hint: "边听边核对歌词时间轴",
                          },
                          ...trackMenuItems(t, {
                            after: () => void reload(),
                            onPreviewLyric: () => setPreviewTrack(t),
                          }),
                        ]}
                      />
                    </div>
                    {playing === t.id ? <TrackAudition trackId={t.id} /> : null}
                  </div>
                );
              })
            ) : (
              <p className="muted">{__t("这张专辑还没有曲目明细。")}</p>
            )}
          </div>
        </>
      ) : null}

      {spectrum ? <SpectrumModal trackId={spectrum.id} title={spectrum.title} onClose={() => setSpectrum(null)} /> : null}
      {lyricTrack ? <LyricEditor track={lyricTrack} onClose={() => setLyricTrack(null)} onSaved={() => void reload()} /> : null}
      {candTrack ? <CandidatePicker track={candTrack} onClose={() => setCandTrack(null)} onSaved={() => void reload()} /> : null}
      {tagTrack ? <TagEditor track={tagTrack} dir={album?.dir || ""} onClose={() => setTagTrack(null)} onSaved={() => void reload()} /> : null}
      {tagAlbum && album ? <AlbumTagEditor album={album} onClose={() => setTagAlbum(false)} onSaved={() => void reload()} /> : null}
      {preview && album ? <AlbumPreviewModal album={album} onClose={() => setPreview(false)} /> : null}
      {scrapePreview && album ? (
        <AlbumScrapePreview album={album} onClose={() => setScrapePreview(false)} onDone={() => void reload()} />
      ) : null}
      {matchOpen && album ? (
        <AlbumVersionPicker album={album} onClose={() => setMatchOpen(false)} onDone={() => void reload()} />
      ) : null}
      {previewTrack ? <LyricPreviewModal track={previewTrack} onClose={() => setPreviewTrack(null)} /> : null}
    </Modal>
  );
}

export function stateBadge(al: Album) {
  const st = al.stats || {};
  if ((st.bad || 0) > 0) return <Badge kind="bad">{__t(`${st.bad} 严重`)}</Badge>;
  if ((st.missing || 0) > 0) return <Badge kind="warn">{__t(`${st.missing} 缺词`)}</Badge>;
  if (((st.warn || 0) + (st.info || 0)) > 0) return <Badge kind="warn">{__t(`${(st.warn || 0) + (st.info || 0)} 提醒`)}</Badge>;
  return <Badge kind="ok">{__t("正常")}</Badge>;
}
