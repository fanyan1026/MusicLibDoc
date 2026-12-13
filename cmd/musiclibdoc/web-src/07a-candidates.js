(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr, trApiItem, trServer, apiErrTexts } = MLD.i18n;
const { showModal, hideModal, isCurrentModalRequest } = MLD.ui;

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

MLD.ui.openCandidates = openCandidates;
})(window.MLD = window.MLD || {});
