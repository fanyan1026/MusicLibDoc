(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, mediaUrl, toast } = MLD.core;
const { tr, trApi, trApiItem } = MLD.i18n;
const { showModal } = MLD.ui;

/* 一句歌词可能带译文（后端把同一时间轴的中文/英文合并成一条，用 \n 分隔）
   inter：主句 + 译文小字两行；merge：拼成一行；std：不合并，原样一句一行 */
function lyricHtml(text, mode) {
  const parts = String(text || "♪").split("\n").map(s => s.trim()).filter(Boolean);
  if (!parts.length) return "♪";
  if (mode === "merge") return esc(parts.join(" / "));
  if (mode === "std") return esc(parts.join(" "));
  return esc(parts[0]) + parts.slice(1).map(s => `<span class="lxt">${esc(s)}</span>`).join("");
}

/* 试听 + 歌词联动：点歌词行可跳到对应时间，逐句核对对不对 */
async function playTrack(trackId) {
  let d;
  try { d = await MLD.net.api("/api/lyrics?track=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const mode = S.bi || "inter";
  // 标准：原样每句一行；交错/合并：同一时间轴的中英两句并成一条
  const lines = (mode === "std" ? (d.plain || d.lines) : d.lines) || [];
  const BI_LABEL = { inter: tr("交错"), merge: tr("合并"), std: tr("标准") };
  let savedOffset = parseInt((d.meta || {}).offset, 10) || 0;
  let previewOffset = savedOffset;
  let baseTimes = lines.map(l => Number(l.t) || 0);
  const offsetTools = lines.length ? '<div class="offset-tools">' +
        "<span>" + tr("整体偏移") + "</span>" +
        '<button class="mini" data-offset="-500">' + tr("-0.5 秒") + "</button>" +
        '<button class="mini" data-offset="-100">' + tr("-0.1 秒") + "</button>" +
        '<output id="plOffsetValue">' + MLD.jobs.offsetLabel(savedOffset) + "</output>" +
        '<button class="mini" data-offset="100">' + tr("+0.1 秒") + "</button>" +
        '<button class="mini" data-offset="500">' + tr("+0.5 秒") + "</button>" +
        '<button class="mini" id="plOffsetReset">' + tr("归零") + "</button>" +
        '<span style="flex:1"></span>' +
        '<button class="mini primary" id="plOffsetSave" disabled>' + tr("保存偏移") + "</button>" +
        '<span class="offset-hint">' + tr("正数让歌词更晚，负数让歌词更早；调整立即用于本页试听，保存后才写入 LRC 的 [offset:]。") + "</span>" +
      "</div>" : "";
  const lyricRows = lines.map((l, i) =>
    '<div class="lyric-line" data-i="' + i + '" data-t="' + l.t + '">' +
      '<span class="lt">' + esc(MLD.jobs.fmtTimeCS(l.t)) + '</span><span class="lx">' + lyricHtml(l.text, mode) + "</span>" +
    "</div>").join("");
  const lyricList = lines.length ? lyricRows
    : '<div class="empty">' + tr("这首歌没有可联动的歌词") + (d.raw ? tr("，只有文本预览") : "") + "</div>";
  const body = `
    <div class="player">
      <audio id="plAudio" controls preload="metadata" src="${mediaUrl(MLD.net.apiUrl("/api/audio") + "?track=" + encodeURIComponent(trackId))}"></audio>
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
    let savingOffset = false;
    const applyOffset = () => {
      const delta = (previewOffset - savedOffset) / 1000;
      rows.forEach((row, i) => {
        const value = Math.max(0, Math.round((baseTimes[i] + delta) * 1000) / 1000);
        lines[i].t = value;
        row.setAttribute("data-t", value);
        row.querySelector(".lt").textContent = MLD.jobs.fmtTimeCS(value);
      });
      $("#plOffsetValue").textContent = MLD.jobs.offsetLabel(previewOffset);
      offsetButtons.forEach(b => { b.disabled = savingOffset; });
      resetButton.disabled = savingOffset;
      saveButton.disabled = savingOffset || previewOffset === savedOffset;
      tick();
    };
    offsetButtons.forEach(b => b.addEventListener("click", () => {
      const delta = parseInt(b.getAttribute("data-offset"), 10) || 0;
      previewOffset = Math.max(-3600000, Math.min(3600000, previewOffset + delta));
      applyOffset();
    }));
    resetButton.addEventListener("click", () => { previewOffset = 0; applyOffset(); });
    saveButton.addEventListener("click", async () => {
      if (saveButton.disabled) return;
      savingOffset = true;
      applyOffset();
      try {
        const r = await MLD.net.api("/api/lrc/offset", { method: "POST", body: JSON.stringify({ id: trackId, offset_ms: previewOffset }) });
        savedOffset = previewOffset;
        baseTimes = lines.map(l => l.t);
        savingOffset = false;
        applyOffset();
        // 后端 message 之前没人读：这里按 message_code 本地化，旧后端回退中文查表。
        toast(trApiItem({ code: r.message_code, params: r.message_params, message: r.message }), "ok");
        MLD.settings.refreshData().catch(() => {});
      } catch (e) {
        savingOffset = false;
        applyOffset();
        toast(tr("保存偏移失败：{error}", { error: e.message }), "err");
      }
    });
  }
  const reportAudioError = async () => {
    if (!audio.isConnected) return;
    let detail = "";
    try {
      // 用带 Range 的 GET 而非 HEAD：后端错误 JSON 写在 body 里，HEAD 没有 body，
      // 之前只显示「HTTP 404」看不到「音频文件不存在：xxx」这类确切原因。
      // Range 只取首字节，命中音频时也不会下载整首歌。
      const res = await fetch(audio.currentSrc || audio.src, { headers: { Range: "bytes=0-0" } });
      if (!res.ok) {
        let d = {};
        try { d = await res.json(); } catch (e) { /* 非 JSON 响应 */ }
        detail = trApi(d) || ("HTTP " + res.status);
      }
    } catch (e) { detail = tr("连不上音频服务"); }
    // 同时拉诊断接口，把 stat/ACL/权限错误码一起显示，直接区分「文件不在」和「无权限」。
    let diag = "";
    try {
      const dr = await MLD.net.api("/api/diag/audio?track=" + encodeURIComponent(trackId));
      const bits = [];
      if (dr.stat_error) bits.push(tr("stat失败:{error}", { error: dr.stat_error }));
      if (dr.stat_ok) bits.push(tr("stat成功 size={size}", { size: dr.size }));
      if (dr.safe_inside === false) bits.push(tr("不在音乐目录"));
      if (dr.acl_allows === false) bits.push(tr("用户ACL拒绝"));
      // stat 能过但 open 报 permission denied 时，几乎都是应用账号（musiclibdoc）
      // 不是文件属主、且文件没有 others/group 读权限。把两边 uid 和权限位带出来，
      // 一眼就能判断该去飞牛授权还是改文件权限。
      if (dr.process_uid >= 0) bits.push(tr("进程uid={uid}:{gid}", { uid: dr.process_uid, gid: dr.process_gid }));
      if (dr.file_uid >= 0) bits.push(tr("文件uid={uid}:{gid} mode={mode}", { uid: dr.file_uid, gid: dr.file_gid, mode: dr.file_mode || "-" }));
      if (dr.open_error) bits.push(tr("open失败:{error}", { error: dr.open_error }));
      if (dr.step) bits.push(tr("阶段:{step}", { step: dr.step }));
      if (dr.name) bits.push(tr("文件:{name}", { name: dr.name }));
      diag = bits.join("; ");
    } catch (e) { /* 诊断失败不影响主提示 */ }
    toast(tr("试听加载失败：{detail}{diag}", {
      detail: detail || tr("浏览器无法解码该音频，或应用账号读不到文件"),
      diag: diag ? tr("\n诊断：{diag}", { diag }) : "",
    }), "err");
  };
  audio.addEventListener("error", reportAudioError);
  S.player = audio;
  // 「试听核对」按钮本身是用户手势，打开后直接起播；浏览器若拦截自动播放则静默忽略。
  audio.play().catch(() => {});
}

MLD.ui.playTrack = playTrack;
})(window.MLD = window.MLD || {});
