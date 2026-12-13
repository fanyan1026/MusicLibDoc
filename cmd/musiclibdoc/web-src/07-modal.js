(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, mediaUrl, api, toast } = MLD.core;
const { tr, trServer, trApi, trApiItem, apiErrTexts } = MLD.i18n;

function showModal(title, sub, html, footer) {
  const request = ++MLD.shared.modalRequestSeq;
  $("#modalTitle").textContent = title;
  $("#modalSub").textContent = sub || "";
  $("#modalBody").innerHTML = html;
  const foot = $("#modalFoot");
  if (foot) {
    foot.innerHTML = footer || "";
    foot.classList.toggle("hidden", !footer);
  }
  $("#modal").classList.remove("hidden");
  return request;
}

function isCurrentModalRequest(request) {
  return request === MLD.shared.modalRequestSeq && !$("#modal").classList.contains("hidden");
}

function hideModal() {
  const closing = MLD.shared.modalRequestSeq;
  MLD.shared.modalRequestSeq++;
  // 关闭弹窗即取消它启动的后台查询任务（查询类任务只为渲染弹窗，关了就没意义）。
  MLD.actions.cancelModalJobs(closing);
  if (S.player) { try { S.player.pause(); } catch (e) {} S.player = null; }
  $("#modal").classList.add("hidden");
}

// 候选弹窗的手动查询条：检索失败时也要保留，否则只能关掉弹窗从头再来。
function candidateSearchBar(t, q2, hint) {
  const text = hint || tr("歌名/标签不对？手动写个名字再搜一次（留空 = 用本地标签，回车即查）。");
  return `<div class="vsearch">
    <div class="hint">${esc(text)}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("歌曲名")}</span><input id="mCName" type="text" placeholder="${tr("歌名，如 海阔天空")}" value="${esc((q2 && q2.title) || (t && t.title) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mCArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc((q2 && q2.artist) || (t && t.artist) || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mCAlbum" type="text" placeholder="${tr("专辑（可空）")}" value="${esc((q2 && q2.album) || (t && t.album) || "")}"></label>
      <button class="btn small primary" id="mCGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

async function openCandidates(trackId, opts) {
  const t = S.tracks[trackId];
  const q2 = opts || {};
  const request = showModal(tr("智能匹配歌词"), (t ? `${t.artist} - ${t.title}` : ""), `<div class="empty"><span class="spin"></span>${tr("正在多源检索并评估歌词质量…")}</div>`);
  const qs = ["track_id=" + encodeURIComponent(trackId)];
  ["title", "artist", "album"].forEach(k => { if (q2[k]) qs.push(k + "=" + encodeURIComponent(q2[k])); });
  try {
    // 多源检索改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await MLD.actions.runQueryJob(MLD.net.api("/api/candidates?" + qs.join("&")), tr("检索歌词候选"), request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      const qFail = d.query || {};
      $("#modalBody").innerHTML = candidateSearchBar(t, {
        title: q2.title || qFail.title,
        artist: q2.artist || qFail.artist,
        album: q2.album || qFail.album,
      }) + `<div class="empty">${tr("检索失败：{error}", { error: esc(d.__error__) })}</div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    const list = Array.isArray(d.candidates) ? d.candidates : [];
    // 后端已用文件真实标签纠正搜索词（库里的 artist/album 可能是目录名兜底值），
    // 用它回填搜索框，否则框里显示的还是错的目录名。用户手动改过的值仍优先。
    const qShow = d.query || {};
    const bar = candidateSearchBar(t, {
      title: q2.title || qShow.title,
      artist: q2.artist || qShow.artist,
      album: q2.album || qShow.album,
    },
      tr("已找到 {n} 个可下载候选，按综合分排序。歌名/标签不对？手动写个名字再搜一次（留空 = 用文件标签，回车即查）。", { n: list.length }));
    if (!list.length) {
      $("#modalBody").innerHTML = bar + `<div class="empty">${tr("没有找到候选")}${d.errors && d.errors.length ? "<br><small>" + esc(apiErrTexts(d, 10).join("; ")) + "</small>" : ""}<br><small>${tr("如果这首本来就是纯音乐，直接在曲目行点「标纯音乐」即可。")}</small></div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    $("#modalBody").innerHTML = bar + list.map((c, i) => `
      <div class="cand ${c.recommended ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc(c.source)}</span>
          ${c.recommended ? '<span class="rec-tag">' + tr("推荐") + "</span>" : ""}
          <h4>${esc(c.title)}</h4>
          <span class="muted">${esc(c.artist)}${c.duration ? " · " + c.duration.toFixed(0) + "s" : ""}</span>
          <span class="score">${tr("综合 {score} / 元数据 {meta}", { score: "<b>" + c.final_score + "</b>", meta: c.metadata_score })}</span>
        </div>
        <div class="reasons">${(c.reasons || []).map(r => '<span class="reason">' + esc(r) + "</span>").join("")}</div>
        <div class="preview">${esc((c.preview || "").split("\n").slice(0, 12).join("\n"))}</div>
        <div class="cand-foot">
          <button class="btn small ghost" data-toggle="${i}">${tr("展开全文")}</button>
          <button class="btn small ghost" data-inst="${i}" title="${tr("这首歌没有真人声/平台只给了说明文字：标记纯音乐并写占位歌词，之后不再报缺歌词")}">${tr("这是纯音乐")}</button>
          <button class="btn small primary" data-use="${i}">${i === 0 ? tr("使用这份歌词") : tr("改用这份")}</button>
        </div>
      </div>`).join("") + (d.errors && d.errors.length ? `<div class="hint">${tr("部分源不可用：{errors}", { errors: esc(apiErrTexts(d, 10).join("; ")) })}</div>` : "");

    bindCandidateSearch(trackId, opts);
    $$("#modalBody [data-toggle]").forEach(btn => btn.addEventListener("click", () => {
      const i = +btn.getAttribute("data-toggle");
      const box = btn.closest(".cand").querySelector(".preview");
      const full = list[i].preview || "";
      if (box.dataset.full) { box.textContent = full.split("\n").slice(0, 12).join("\n"); box.dataset.full = ""; btn.textContent = tr("展开全文"); }
      else { box.textContent = full; box.dataset.full = "1"; btn.textContent = tr("收起"); }
    }));
    $$("#modalBody [data-inst]").forEach(btn => btn.addEventListener("click", async () => {
      $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = true);
      btn.textContent = tr("处理中…");
      try {
        const r = await MLD.net.api("/api/track/flag", {
          method: "POST", body: JSON.stringify({ id: trackId, flag: "instrumental", value: true })
        });
        toast(r.message_code
          ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
          : (trServer(r.message) || tr("已标记纯音乐")), "ok");
        if (isCurrentModalRequest(request)) hideModal();
        await MLD.settings.refreshData();
      } catch (e) {
        toast(tr("标记失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = false);
        btn.textContent = tr("这是纯音乐");
      }
    }));
    $$("#modalBody [data-use]").forEach(btn => btn.addEventListener("click", async () => {
      const c = list[+btn.getAttribute("data-use")];
      if (!c) return toast(tr("候选已经失效，请重新检索"), "err");
      $$("#modalBody [data-use]").forEach(b => b.disabled = true);
      const oldText = btn.textContent;
      btn.textContent = tr("写入中…");
      try {
        const job = await MLD.actions.startJob(MLD.net.api("/api/candidates/save", {
          method: "POST",
          body: JSON.stringify(MLD.actions.withDryRun({
            track_id: trackId,
            choice: { source: c.source, id: c.id, title: c.title, artist: c.artist, score: c.final_score, text: c.text || "" },
          })),
        }), tr("写入歌词"));
        if (!isCurrentModalRequest(request)) return;
        if (job) hideModal();
        else {
          $$("#modalBody [data-use]").forEach(b => b.disabled = false);
          btn.textContent = oldText;
        }
      } catch (e) {
        toast(tr("写入失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use]").forEach(b => b.disabled = false);
        btn.textContent = oldText;
      }
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = candidateSearchBar(t, q2) +
      `<div class="empty">${tr("检索失败：{error}", { error: esc(e.message) })}</div>`;
    bindCandidateSearch(trackId, q2);
  }
}

/* 单曲候选弹窗里的手动查询：改歌名/歌手/专辑后重搜 */
function bindCandidateSearch(trackId, opts) {
  const go = $("#mCGo");
  if (!go) return;
  const fire = () => {
    const title = ($("#mCName") && $("#mCName").value || "").trim();
    const artist = ($("#mCArtist") && $("#mCArtist").value || "").trim();
    const album = ($("#mCAlbum") && $("#mCAlbum").value || "").trim();
    if (!title && !artist) return toast(tr("先填一个歌名或歌手"), "err");
    openCandidates(trackId, { title, artist, album });
  };
  go.addEventListener("click", fire);
  ["mCName", "mCArtist", "mCAlbum"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") fire(); });
  });
}

async function previewTrack(trackId) {
  try {
    const d = await MLD.net.api("/api/preview?track_id=" + encodeURIComponent(trackId));
    showModal(tr("歌词预览"), d.track.name, `<div class="hint">${tr("编码：{enc}{convert}", { enc: esc(d.lrc_info.encoding || tr("无歌词")), convert: d.lrc_info.needs_convert ? tr("（建议转 UTF-8）") : "" })}</div>
      <div class="preview" style="max-height:52vh">${esc(d.lrc || tr("（无歌词文件）"))}</div>
      ${S.viewer ? "" : `<div class="cand-foot"><button class="primary" id="pvEdit">${tr("编辑歌词")}</button></div>`}`);
    const editBtn = $("#pvEdit");
    if (editBtn) editBtn.addEventListener("click", () => openEditor(trackId));
  } catch (e) { toast(e.message, "err"); }
}

/* 标签编辑：只按每一首歌改，不提供“整张专辑一起改” */
function openTrackMetaEditor(t, preview) {
  if (!t || !t.id) return toast(tr("曲目不存在"), "err");
  const al = (S.lib.albums || []).find(a => a.id === t.album_id ||
    (a.tracks || []).some(x => x.id === t.id)) || {};
  openMetaEditor([t], {
    albumId: al.id || t.album_id,
    sub: t.name || t.title || "",
    preview: preview || null,
  });
}

function openAlbumTagPreview(al, preview) {
  openMetaEditor(al.tracks || [], {
    albumId: al.id,
    sub: al.dir || al.name || "",
    preview: preview || null,
  });
}

function openMetaEditor(tracks, opts) {
  const pv = opts.preview || {};
  const pvTracks = {};
  (pv.tracks || []).forEach(x => { pvTracks[x.id] = x; });
  const pAlbum = pv.album || {};
  const rows = tracks.map((t, i) => {
    const p = pvTracks[t.id] || {};
    return `
    <div class="meta-row">
      <span class="meta-idx">${i + 1}</span>
      <input class="me-title" data-tid="${esc(t.id)}" value="${esc(t.title || t.name || "")}" placeholder="${esc(p.suggest_title || tr("标题"))}">
      <input class="me-artist" data-tid="${esc(t.id)}" value="${esc(t.artist || "")}" placeholder="${tr("演唱者，可写 A / B")}">
      <input class="me-album" data-tid="${esc(t.id)}" value="${esc(pAlbum.name || t.album || t.album_name || "")}" placeholder="${tr("专辑名")}">
      <input class="me-album-artist" data-tid="${esc(t.id)}" value="${esc(pAlbum.artist || t.album_artist_tag || "")}" placeholder="${tr("专辑艺人")}">
      <input class="me-track" data-tid="${esc(t.id)}" value="${esc(p.suggest_no || t.track_no || "")}" placeholder="${tr("轨号")}">
    </div>`;
  }).join("");
  const summary = pv.matched
    ? tr("刮削结果：平台专辑「{album}」 / 艺人「{artist}」", { album: esc(pv.album && pv.album.name || ""), artist: esc(pv.album && pv.album.artist || "") })
    : tr("当前专辑还没有匹配平台专辑，下面是本地现有标签");
  const oneTrack = tracks.length === 1 ? tracks[0] : null;
  const coverBlock = oneTrack ? `
    <div class="me-cover">
      <img id="meCoverImg" src="${mediaUrl("/api/track/cover?track_id=" + encodeURIComponent(oneTrack.id))}" alt="" onerror="this.classList.add('empty')">
      <div class="me-cover-side">
        <b>${tr("封面")}</b>
        <span class="hint">${tr("当前这首歌的封面。选图后会压成 JPEG，只嵌入这一首，不动同专辑其他曲目。")}</span>
        <div class="me-cover-actions">
          <button class="ghost" id="meCoverPick">${tr("选择图片")}</button>
          <button class="ghost" id="meCoverReset" disabled>${tr("恢复原封面")}</button>
          <span class="muted" id="meCoverState">${tr("未更换")}</span>
        </div>
      </div>
    </div>` : "";
  // sub 由 showModal 用 textContent 写入，这里不能再 esc，否则 & ' 会显示成实体。
  showModal(tracks.length === 1 ? tr("编辑歌曲标签") : tr("确认刮削结果"), opts.sub || "", `
    <div class="ed-meta">
      <span>${summary}</span>
      <span>${tr("每首单独写入，不会整张专辑一起覆盖")}</span>
      <span>${tr("写入前留底、写后校验，不通过自动还原")}</span>
    </div>
    <p class="hint" style="margin:0 0 8px">${tr("只改这一首的标签和封面；专辑名/专辑艺人留空则保持原值。平台建议的曲名会显示在输入框的提示里，不会自动覆盖本地标题。")}</p>
    ${coverBlock}
    <div class="meta-head"><span>#</span><span>${tr("标题")}</span><span>${tr("演唱者")}</span><span>${tr("专辑名")}</span><span>${tr("专辑艺人")}</span><span>${tr("轨号")}</span></div>
    <div class="meta-tracks">${rows}</div>
    <div class="ed-foot">
      <span class="muted">${tr("只写有变化的字段，未改的曲目不会重写")}</span>
      <span style="flex:1"></span>
      <button class="ghost" id="meCancel">${tr("取消")}</button>
      <button class="primary" id="meSave">${tr("写入标签")}</button>
    </div>`);
  let pendingCover = null;
  if (oneTrack) {
    const coverImg = $("#meCoverImg");
    const coverState = $("#meCoverState");
    const coverReset = $("#meCoverReset");
    const originalCover = coverImg.getAttribute("src");
    $("#meCoverPick").addEventListener("click", async () => {
      try {
        const data = await pickImageAsJPEG();
        if (!data) return;
        pendingCover = data;
        coverImg.src = data;
        coverImg.classList.remove("empty");
        coverState.textContent = tr("已选择新封面，写入后生效");
        coverReset.disabled = false;
      } catch (e) {
        toast(tr("读取图片失败：{error}", { error: e.message }), "err");
      }
    });
    coverReset.addEventListener("click", () => {
      pendingCover = null;
      coverImg.src = originalCover;
      coverImg.classList.remove("empty");
      coverState.textContent = tr("未更换");
      coverReset.disabled = true;
    });
  }
  $("#meCancel").addEventListener("click", hideModal);
  $("#meSave").addEventListener("click", async () => {
    const payload = {
      album_id: opts.albumId,
      tracks: tracks.map(t => {
        const titleEl = $(`.me-title[data-tid="${cssAttr(t.id)}"]`);
        if (!titleEl) return null;
        return {
          id: t.id,
          title: titleEl.value.trim(),
          artist: $(`.me-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album: $(`.me-album[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          album_artist: $(`.me-album-artist[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          track_no: $(`.me-track[data-tid="${cssAttr(t.id)}"]`).value.trim(),
          ...(oneTrack && t.id === oneTrack.id && pendingCover ? { cover_data: pendingCover } : {}),
        };
      }).filter(Boolean),
    };
    const btn = $("#meSave");
    btn.disabled = true;
    btn.textContent = tr("写入中…");
    try {
      const r = await MLD.net.api("/api/album/meta/edit", { method: "POST", body: JSON.stringify(payload) });
      hideModal();
      await MLD.library.loadLibrary();
      MLD.tree.renderTree();
      MLD.main.renderMain();
      const failed = (r.failed || []);
      toast(tr("已写入 {ok} 首{failed}", {
        ok: r.changed || 0,
        failed: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
      }), failed.length ? "err" : "ok");
      if (failed.length) {
        MLD.ui.confirmDo(tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
      }
    } catch (e) {
      btn.disabled = false;
      btn.textContent = tr("写入标签");
      toast(tr("写入失败：{error}", { error: e.message }), "err");
    }
  });
}

function cssAttr(v) {
  return String(v == null ? "" : v).replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

/* 选一张本地图片，压到最长边 1200px 的 JPEG，避免 4 MiB 请求上限。 */
function pickImageAsJPEG() {
  return new Promise((resolve, reject) => {
    const inp = document.createElement("input");
    inp.type = "file";
    inp.accept = "image/jpeg,image/png,image/webp";
    inp.addEventListener("change", () => {
      const f = inp.files && inp.files[0];
      if (!f) return resolve(null);
      if (!/^image\//.test(f.type)) return reject(new Error(tr("不是图片文件")));
      if (f.size > 20 * 1024 * 1024) return reject(new Error(tr("图片超过 20MB")));
      const url = URL.createObjectURL(f);
      const img = new Image();
      img.onload = () => {
        try {
          const max = 1200;
          const scale = Math.min(1, max / Math.max(img.naturalWidth || 1, img.naturalHeight || 1));
          const w = Math.max(1, Math.round((img.naturalWidth || 1) * scale));
          const h = Math.max(1, Math.round((img.naturalHeight || 1) * scale));
          const cv = document.createElement("canvas");
          cv.width = w; cv.height = h;
          const ctx = cv.getContext("2d");
          ctx.fillStyle = "#fff";
          ctx.fillRect(0, 0, w, h);
          ctx.drawImage(img, 0, 0, w, h);
          let q = 0.86, out = cv.toDataURL("image/jpeg", q);
          while (out.length > 3_400_000 && q > 0.5) {
            q = Math.max(0.5, q - 0.08);
            out = cv.toDataURL("image/jpeg", q);
          }
          URL.revokeObjectURL(url);
          resolve(out);
        } catch (e) {
          URL.revokeObjectURL(url);
          reject(e);
        }
      };
      img.onerror = () => { URL.revokeObjectURL(url); reject(new Error(tr("图片解码失败"))); };
      img.src = url;
    });
    inp.click();
  });
}

async function openEditor(trackId) {
  let d;
  try { d = await MLD.net.api("/api/lrc/edit?track_id=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const st = d.stats || {};
  const samples = (st.bad_samples || []).map((b, i) =>
    `<button class="chip" data-jump="${b.line}">${tr("第 {n} 行", { n: b.line })}</button>`).join("");
  // 记住这次弹窗的序号：保存是异步的，中途用户可能关掉或换成另一首歌的编辑框。
  const req = showModal(tr("编辑歌词"), d.track.name, `
    <div class="ed-meta">
      <span>${tr("编码：{enc}{convert}", { enc: `<b>${esc((d.lrc_info && d.lrc_info.encoding) || tr("无歌词"))}</b>`, convert: d.lrc_info && d.lrc_info.needs_convert ? tr(" · 建议保存为 UTF-8") : "" })}</span>
      <span>${tr("行数：{n}", { n: `<b id="edLines">${st.lines || 0}</b>` })}</span>
      <span>${tr("疑似乱码：{n} 行", { n: `<b style="color:${st.bad_lines ? "var(--amber)" : "var(--lime)"}">${st.bad_lines || 0}</b>` })}</span>
      <span class="muted" title="${esc(d.path || "")}">${esc((d.path || tr("（还没有歌词文件，保存即新建）")).split(/[\\/]/).pop())}</span>
    </div>
    ${samples ? `<div class="ed-bad">${tr("跳到乱码行：{chips}", { chips: samples })}</div>` : ""}
    <div class="ed-tools">
      <input id="edFind" placeholder="${tr("乱码原文（可只填那个字）")}">
      <input id="edRepl" placeholder="${tr("替换成")}">
      <button id="edAll">${tr("全部替换")}</button>
      <label class="chk"><input type="checkbox" id="edRegex"> ${tr("正则")}</label>
    </div>
    <textarea id="lrcText" class="lrc-edit" spellcheck="false" placeholder="${tr("每行格式：[00:12.34]歌词文本")}">${esc(d.text || "")}</textarea>
    <div class="ed-foot">
      <span class="muted" id="edStat">${tr("{lines} 行 / {chars} 字符", { lines: st.lines || 0, chars: (d.text || "").length })}</span>
      <span style="flex:1"></span>
      <button id="edReload">${tr("重新载入")}</button>
      <button id="edDry" class="ghost">${tr("仅预检")}</button>
      <button id="edSave" class="primary">${tr("保存歌词")}</button>
    </div>`);
  const ta = $("#lrcText");
  const stat = () => {
    const lines = ta.value.split("\n").length;
    $("#edStat").textContent = tr("{lines} 行 / {chars} 字符", { lines, chars: ta.value.length });
    $("#edLines").textContent = lines;
  };
  ta.addEventListener("input", stat);
  $$("#modalBody [data-jump]").forEach(b => b.addEventListener("click", () => {
    const n = parseInt(b.getAttribute("data-jump"), 10);
    const lines = ta.value.split("\n");
    let pos = 0;
    for (let i = 0; i < n - 1 && i < lines.length; i++) pos += lines[i].length + 1;
    ta.focus();
    ta.setSelectionRange(pos, pos + (lines[n - 1] || "").length);
    ta.scrollTop = Math.max(0, (n - 3) * 22);
    toast(tr("已选中第 {n} 行", { n }), "ok");
  }));
  $("#edAll").addEventListener("click", () => {
    const find = $("#edFind").value;
    const repl = $("#edRepl").value;
    if (!find) return toast(tr("先填要替换的原文"), "err");
    let out, hits = 0;
    if ($("#edRegex").checked) {
      try {
        const re = new RegExp(find, "g");
        out = ta.value.replace(re, () => { hits++; return repl; });
      } catch (e) { return toast(tr("正则不合法：{error}", { error: e.message }), "err"); }
    } else {
      out = ta.value.split(find).join(repl);
      hits = ta.value.split(find).length - 1;
    }
    ta.value = out;
    stat();
    toast(hits ? tr("替换了 {n} 处", { n: hits }) : tr("没找到这段文字"), hits ? "ok" : "err");
  });
  $("#edReload").addEventListener("click", () => openEditor(trackId));
  $("#edDry").addEventListener("click", e => saveEditor(trackId, ta.value, true, req, e.currentTarget));
  $("#edSave").addEventListener("click", e => saveEditor(trackId, ta.value, false, req, e.currentTarget));
}

async function saveEditor(trackId, text, dryRun, req, btn) {
  // 重入保护：写盘+校验要几秒，双击「保存」会重复提交两次 /api/lrc/save；
  // 两个按钮一起禁用，任意一个在途时直接忽略后续点击。
  const btns = [$("#edDry"), $("#edSave")].filter(Boolean);
  if (btns.some(b => b.disabled) || (btn && btn.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  const reqId = req == null ? MLD.shared.modalRequestSeq : req;
  try {
    const r = await MLD.net.api("/api/lrc/save", { method: "POST", body: JSON.stringify({ id: trackId, text, dry_run: dryRun }) });
    // 保存结果文案优先按后端 message_code 本地化；旧后端没有码时回退中文查表。
    const savedMsg = trApiItem({ code: r.message_code, params: r.message_params, message: r.message });
    // 保存期间用户可能已经关掉这个编辑框、又打开了另一首歌：
    // 这时只如实提示这次保存的结果，绝不能替用户关掉新弹窗，也不按旧数据刷新界面。
    if (!isCurrentModalRequest(reqId)) {
      toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
      if (!dryRun && r.job && r.job.id) MLD.jobs.watchJob(r.job);
      return;
    }
    toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
    if (!dryRun) {
      hideModal();
      if (r.job && r.job.id) MLD.jobs.watchJob(r.job);
      await MLD.settings.refreshData();
    }
  } catch (e) { toast(tr("保存失败：{error}", { error: e.message }), "err"); }
  finally { btns.forEach(b => { b.disabled = false; }); }
}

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

/* 弹窗入口：新模块用 MLD.ui.showModal / hideModal；旧代码继续用全局函数。 */
window.MLD = window.MLD || {};
MLD.ui = MLD.ui || {};
MLD.ui.showModal = showModal;
MLD.ui.hideModal = hideModal;
MLD.ui.isCurrentModalRequest = isCurrentModalRequest;
Object.assign(MLD.ui, {
  openCandidates, previewTrack, openTrackMetaEditor, openAlbumTagPreview,
  openMetaEditor, openEditor, playTrack,
});
})(window.MLD = window.MLD || {});
