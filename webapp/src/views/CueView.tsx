/**
 * 音轨分割：列出「整轨 + .cue」的组合，按 cue 分割成单曲，或把 cue 里的信息写回标签。
 *
 * 分割是不可逆的写操作，所以每行都要求先选好输出位置（默认 cue 同目录），
 * 行动作上再确认一次；分割结果会进扫描队列，完成后回「乐库专辑」看。
 */
import { useState } from "react";
import { post } from "../api/client";
import { Badge, Empty } from "../components";
import { useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import { useAuth } from "../stores/auth";
import { t, trText } from "../i18n";

export default function CueView() {
  const viewer = useAuth((s) => s.viewer);
  const { cueItems, cueError, cueLoading, loadCue } = useTools();
  const [busyKey, setBusyKey] = useState("");
  const [outDirs, setOutDirs] = useState<Record<string, string>>({});

  const act = async (key: string, path: string, body: Record<string, unknown>, ok: string) => {
    setBusyKey(key);
    try {
      await post(path, body);
      useUi.getState().toastOk(ok);
      await loadCue();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusyKey("");
    }
  };

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{t("ui.cue.cue_split")}</h2>
          <p className="muted">
            {cueError
              ? trText(cueError)
              : t("ui.cue.image_tracks_to_split", {
                  n: cueItems.length,
                  state: t(cueLoading ? "ui.cue.refreshing" : "ui.cue.split_tracks_appear_in_library"),
                })}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" onClick={() => void loadCue()}>
            {t("ui.common.rescan")}</button>
        </div>
      </header>

      {!cueError && !cueItems.length ? (
        <Empty title={t("ui.common.no_image_track_cue_found")} hint={t("ui.cue.put_image_flac_same_cue")} />
      ) : null}

      {cueItems.length ? (
        <div className="rows">
          {cueItems.map((it, i) => {
            const cue = String(it.cue || it.src || "");
            const key = `${cue}-${i}`;
            const bad = it.error || it.error_code;
            const mode = String(it.mode || "");
            const audio = String(it.audio || "");
            const outDir = outDirs[key] ?? String(it.out_dir || "");
            return (
              <div key={key} className="row">
                <div className="row-main">
                  <strong className="ellipsis">{cue.split(/[\\/]/).pop() || t("ui.cue.untitled_cue")}</strong>
                  <span className="muted ellipsis">{cue}</span>
                  {mode !== "tag" && !viewer ? (
                    <label className="cue-out-row">
                      <span className="muted">{t("ui.cue.output_location")}</span>
                      <input
                        className="input mono"
                        value={outDir}
                        placeholder={t("ui.common.defaults_to_cue_folder")}
                        disabled={busyKey === key || !!bad || !audio}
                        onChange={(e) => setOutDirs((prev) => ({ ...prev, [key]: e.target.value }))}
                      />
                    </label>
                  ) : null}
                </div>
                <div className="row-tags">
                  {it.tracks ? <Badge kind="info">{t("ui.common.tracks", { n: it.tracks })}</Badge> : null}
                  {mode === "tag" ? <Badge kind="info">{t("ui.common.one_track_per_file")}</Badge> : null}
                  {bad ? <Badge kind="bad">{trText(String(bad))}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      {mode !== "split" ? (
                        <button
                          className="btn tiny"
                          disabled={busyKey === key || !!bad || mode !== "tag"}
                          title={mode !== "tag" ? t("ui.cue.only_one_track_per_file") : ""}
                          onClick={() => void act(key, "/api/cue/tag", { cue }, "已按 cue 写入标签")}
                        >
                          {t("ui.common.write_tags")}</button>
                      ) : null}
                      {mode !== "tag" ? (
                        <button
                          className="btn tiny primary"
                          disabled={busyKey === key || !!bad || !audio}
                          title={!audio ? t("ui.cue.missing_image_audio") : ""}
                          onClick={() => {
                            if (!window.confirm(t("ui.cue.split_into_individual_tracks_original", { file: cue.split(/[\\/]/).pop() || "" }))) return;
                            // 后端 /api/cue/split 同时要求 cue 与 audio，缺 audio 会 400 cue_path_missing。
                            void act(key, "/api/cue/split", { cue, audio, out_dir: outDir.trim() }, "已开始分割，进度见任务条");
                          }}
                        >
                          {t("ui.common.split")}</button>
                      ) : null}
                    </>
                  ) : null}
                </div>
              </div>
            );
          })}
        </div>
      ) : null}
    </section>
  );
}
