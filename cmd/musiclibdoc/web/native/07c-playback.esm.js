/* 原生 ES module 构建产物（源：web-src/07c-playback.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";
import "./07c1-playback-lyric.esm.js";
import "./07c2-audio-diagnose.esm.js";
import "./08-jobs.esm.js";

/*
 * @export ui: playTrack
 * @import core: api, apiUrl, esc, mediaUrl, toast
 * @import dom: $, $$
 * @import i18n: tr, trApiItem, trId
 * @import jobs: fmtTimeCS, offsetLabel

 * @import ui: lyricRowsHtml, offsetToolsHtml, reportAudioError, showModal
 * @import cmd: on, run
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trApiItem, trId } = MLD.i18n;import { $, $$, api, apiUrl, esc, mediaUrl, toast } from "./01-core.esm.js";
import { showModal } from "./07-modal.esm.js";
import { lyricRowsHtml, offsetToolsHtml } from "./07c1-playback-lyric.esm.js";
import { reportAudioError } from "./07c2-audio-diagnose.esm.js";
import { fmtTimeCS, offsetLabel } from "./08-jobs.esm.js";

const S = MLD.state;

/* 试听 + 歌词联动：点歌词行可跳到对应时间，逐句核对对不对。
   歌词行与偏移工具条在 07c1 里生成，加载失败诊断在 07c2 里，均为运行时取用。 */
export async function playTrack(trackId) {
  let d;
  try { d = await api("/api/lyrics?track=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const mode = S.bi || "inter";
  // 标准：原样每句一行；交错/合并：同一时间轴的中英两句并成一条
  const lines = (mode === "std" ? (d.plain || d.lines) : d.lines) || [];
  const BI_LABEL = { inter: tr("交错"), merge: tr("合并"), std: tr("标准") };
  let savedOffset = parseInt((d.meta || {}).offset, 10) || 0;
  let previewOffset = savedOffset;
  // 可调区间由后端算好（[-首句, 时长-末句]），前端只负责夹住，不重复推导。
  const range = d.offset_range || {};
  let minOff = Number.isFinite(range.min_ms) ? range.min_ms : -3600000;
  let maxOff = Number.isFinite(range.max_ms) ? range.max_ms : 3600000;
  // 时长没探测到时后端上界退化为入参上限（+3600s），不能当真实区间展示。
  const rangeKnown = range.max_known !== false;
  const clampOffset = ms => Math.max(minOff, Math.min(maxOff, ms));
  let baseTimes = lines.map(l => Number(l.t) || 0);
  const offsetTools = lines.length ? offsetToolsHtml(savedOffset) : "";
  const lyricList = lines.length ? lyricRowsHtml(lines, mode)
    : '<div class="empty">' + tr("这首歌没有可联动的歌词") + (d.raw ? tr("，只有文本预览") : "") + "</div>";
  const body = `
    <div class="player">
      <audio id="plAudio" controls preload="metadata" src="${mediaUrl(apiUrl("/api/audio") + "?track=" + encodeURIComponent(trackId))}"></audio>
      <div class="player-meta">
        <span>${esc(d.encoding || tr("无歌词"))}</span>
        <span>${lines.length ? tr("{n} 句带时间轴", { n: lines.length }) : tr("没有时间轴")}</span>
        ${d.bilingual ? "<span>" + tr("中英对照 · {mode}", { mode: BI_LABEL[mode] || tr("交错") }) + "</span>" : ""}
        ${d.play && d.play.fix ? '<span class="badge">' + tr("已修复封面元数据（原文件 Chrome 打不开）") + "</span>" : ""}
        ${d.play && d.play.dsd && d.play.ffmpeg_missing ? '<span class="badge">' + tr("服务器缺少 ffmpeg，DSD 无法试听") + "</span>" : ""}
        ${d.play && d.play.transcode ? '<span class="badge">' + tr("已转码试听（{rate} Hz / {bits} bit → 48k/16bit）", { rate: esc(String(d.play.sample_rate || "?")), bits: esc(String(d.play.bits || "?")) }) + "</span>" : ""}
        <span class="muted">${tr("点任意一句跳到该时间，边听边核对")}</span>
      </div>
      ${offsetTools}
      <div class="lyric-list" id="plList">
        ${lyricList}
      </div>
      ${lines.length ? "" : '<div class="preview" style="max-height:30vh">' + esc(d.raw || tr("（无歌词文件）")) + "</div>"}
    </div>`;
  showModal(tr("试听核对"), d.track || "", body);

  const audio = $("#plAudio");
  const list = $("#plList");
  let manualScroll = false;
  let scrollTimer = 0;
  list.addEventListener("scroll", () => {
    manualScroll = true;
    clearTimeout(scrollTimer);
    scrollTimer = setTimeout(() => { manualScroll = false; }, 1800);   // 手动滚动后暂停自动跟随 1.8s
  });
  list.addEventListener("click", e => {
    const row = e.target.closest(".lyric-line");
    if (!row) return;
    audio.currentTime = parseFloat(row.getAttribute("data-t")) || 0;
    audio.play().catch(() => {});
  });
  let tick = () => {};
  if (lines.length) {
    const rows = list.querySelectorAll(".lyric-line");
    let cur = -1;
    tick = () => {
      const t = audio.currentTime;
      let idx = -1;
      for (let i = 0; i < lines.length; i++) { if (lines[i].t <= t + 0.05) idx = i; else break; }
      if (idx !== cur) {
        if (cur >= 0 && rows[cur]) rows[cur].classList.remove("cur");
        cur = idx;
        if (idx >= 0 && rows[idx]) {
          rows[idx].classList.add("cur");
          if (!manualScroll) rows[idx].scrollIntoView({ block: "center", behavior: "smooth" });
        }
      }
    };
    audio.addEventListener("timeupdate", tick);
    audio.addEventListener("seeked", tick);
  }
  if (lines.length) {
    const rows = list.querySelectorAll(".lyric-line");
    const offsetButtons = $$("#modalBody [data-offset]");
    const resetButton = $("#plOffsetReset");
    const saveButton = $("#plOffsetSave");
    const limitLabel = $("#plOffsetLimit");
    const rangeText = () => rangeKnown
      ? trId("ui.playback.offset.range", "可调范围 {min} ~ {max} 秒", { min: offsetLabel(minOff), max: offsetLabel(maxOff) })
      : trId("ui.playback.offset.range_unknown", "可调下限 {min} 秒（时长未探测，上界无法确定，保存后请试听确认）", { min: offsetLabel(minOff) });
    if (limitLabel) limitLabel.textContent = rangeText();
    let savingOffset = false;
    const applyOffset = () => {
      const delta = (previewOffset - savedOffset) / 1000;
      rows.forEach((row, i) => {
        const value = Math.max(0, Math.round((baseTimes[i] + delta) * 1000) / 1000);
        lines[i].t = value;
        row.setAttribute("data-t", value);
        row.querySelector(".lt").textContent = fmtTimeCS(value);
      });
      $("#plOffsetValue").textContent = offsetLabel(previewOffset);
      offsetButtons.forEach(b => { b.disabled = savingOffset; });
      resetButton.disabled = savingOffset;
      saveButton.disabled = savingOffset || previewOffset === savedOffset;
      tick();
    };
    offsetButtons.forEach(b => b.addEventListener("click", () => {
      const delta = parseInt(b.getAttribute("data-offset"), 10) || 0;
      previewOffset = clampOffset(previewOffset + delta);
      applyOffset();
    }));
    resetButton.addEventListener("click", () => { previewOffset = clampOffset(0); applyOffset(); });
    saveButton.addEventListener("click", async () => {
      if (saveButton.disabled) return;
      savingOffset = true;
      applyOffset();
      try {
        const r = await api("/api/lrc/offset", { method: "POST", body: JSON.stringify({ id: trackId, offset_ms: previewOffset }) });
        // 偏移已折进时间戳、[offset:] 被删除：页面上的偏移必须清零并重取时间轴，
        // 否则再点一次保存会把同一段偏移重复叠到时间戳上。
        savedOffset = 0;
        previewOffset = 0;
        const nd = await api("/api/lyrics?track=" + encodeURIComponent(trackId));
        const nl = (mode === "std" ? (nd.plain || nd.lines) : nd.lines) || [];
        baseTimes = lines.map((l, i) => Number((nl[i] || l).t) || 0);
        const nr = nd.offset_range || {};
        if (Number.isFinite(nr.min_ms)) minOff = nr.min_ms;
        if (Number.isFinite(nr.max_ms)) maxOff = nr.max_ms;
        if (limitLabel) limitLabel.textContent = rangeText();
        savingOffset = false;
        applyOffset();
        // 后端 message 之前没人读：这里按 message_code 本地化，旧后端回退中文查表。
        toast(trApiItem({ code: r.message_code, params: r.message_params, message: r.message }), "ok");
        // 时长没探测出来时后端只校验了下界：上界是否合适必须自己听一遍。
        if (r.warning_code) toast(trApiItem({ code: r.warning_code, message: r.warning }), "warn");
        MLD.cmd.run("settings.refreshData").catch(() => {});
      } catch (e) {
        savingOffset = false;
        applyOffset();
        toast(tr("保存偏移失败：{error}", { error: e.message }), "err");
      }
    });
  }
  audio.addEventListener("error", () => { reportAudioError(audio, trackId); });
  S.player = audio;
  // 「试听核对」按钮本身是用户手势，打开后直接起播；浏览器若拦截自动播放则静默忽略。
  audio.play().catch(() => {});
}

// 被多个动作段当入口调用，登记成命令解除双向依赖。
MLD.cmd.on("ui.playTrack", playTrack);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { playTrack });
