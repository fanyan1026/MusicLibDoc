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
import { t, t as __t } from "../i18n";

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
          <h2>{__t("音轨分割")}</h2>
          <p className="muted">
            {cueError
              ? __t(cueError)
              : __t("{n} 个待分割的整轨 · {state}", {
                  n: cueItems.length,
                  state: __t(cueLoading ? "刷新中…" : "分割后可回乐库专辑查看"),
                })}
          </p>
        </div>
        <div className="pane-actions">
          <button className="btn ghost" onClick={() => void loadCue()}>
            {__t("重新扫描")}</button>
        </div>
      </header>

      {!cueError && !cueItems.length ? (
        <Empty title={__t("没有发现整轨 + .cue")} hint={__t("把「整轨.flac + 同名.cue」放进待整理目录，或在设置里指定 CUE 目录。")} />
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
                  <strong className="ellipsis">{cue.split(/[\\/]/).pop() || __t("未命名 cue")}</strong>
                  <span className="muted ellipsis">{cue}</span>
                  {mode !== "tag" && !viewer ? (
                    <label className="cue-out-row">
                      <span className="muted">{__t("输出位置")}</span>
                      <input
                        className="input mono"
                        value={outDir}
                        placeholder={__t("默认输出到 cue 同目录")}
                        disabled={busyKey === key || !!bad || !audio}
                        onChange={(e) => setOutDirs((prev) => ({ ...prev, [key]: e.target.value }))}
                      />
                    </label>
                  ) : null}
                </div>
                <div className="row-tags">
                  {it.tracks ? <Badge kind="info">{__t("{n} 首", { n: it.tracks })}</Badge> : null}
                  {mode === "tag" ? <Badge kind="info">{__t("一轨一文件")}</Badge> : null}
                  {bad ? <Badge kind="bad">{__t(String(bad))}</Badge> : null}
                </div>
                <div className="row-actions">
                  {!viewer ? (
                    <>
                      {mode !== "split" ? (
                        <button
                          className="btn tiny"
                          disabled={busyKey === key || !!bad || mode !== "tag"}
                          title={__t(mode !== "tag" ? "只有「一轨一个文件」的 cue 才需要补标签" : "")}
                          onClick={() => void act(key, "/api/cue/tag", { cue }, "已按 cue 写入标签")}
                        >
                          {__t("写标签")}</button>
                      ) : null}
                      {mode !== "tag" ? (
                        <button
                          className="btn tiny primary"
                          disabled={busyKey === key || !!bad || !audio}
                          title={__t(!audio ? "缺少整轨音频" : "")}
                          onClick={() => {
                            if (!window.confirm(t("把 {file} 分割成单曲？原整轨会保留。", { file: cue.split(/[\\/]/).pop() || "" }))) return;
                            // 后端 /api/cue/split 同时要求 cue 与 audio，缺 audio 会 400 cue_path_missing。
                            void act(key, "/api/cue/split", { cue, audio, out_dir: outDir.trim() }, "已开始分割，进度见任务条");
                          }}
                        >
                          {__t("分割")}</button>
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
