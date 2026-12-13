/* 专辑版本候选列表与选版流程：查询任务、渲染、选版提交 */
async function openVersions(albumId, opts) {
  const al = (S.lib.albums || []).find(a => a.id === albumId) || {};
  const q2 = opts || {};
  const sub = tr("本地 {n} 首 · 文件夹「{dir}」 · {mode}", {
    n: al.stats ? al.stats.tracks : "", dir: al.dir_name || "",
    mode: q2.matchOnly ? tr("选定后只建立平台映射") : tr("先选平台专辑（元数据），再进入歌词预览"),
  });
  const request = showModal(q2.matchOnly ? tr("手动匹配专辑") : tr("选择平台专辑并下载歌词"), sub,
            `<div class="empty"><span class="spin"></span>${tr("正在查平台上的各个版本并比对曲目…")}</div>`);
  const qs = ["album_id=" + encodeURIComponent(albumId)];
  if (q2.album_name) qs.push("album_name=" + encodeURIComponent(q2.album_name));
  if (q2.artist) qs.push("artist=" + encodeURIComponent(q2.artist));
  if (q2.platforms) qs.push("platforms=" + encodeURIComponent(q2.platforms));
  try {
    // 专辑版本查询改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = (await runQueryJob(api("/api/album/versions?" + qs.join("&")), tr("查询专辑版本"), request)) || {};
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      $("#modalBody").innerHTML = versionSearchHtml({
        name: q2.album_name || al.name || "",
        artist: q2.artist || al.artist || "",
        platforms: q2.platforms || "all",
      }) + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(d.__error__) })}</div>`;
      bindVersionSearch(albumId, q2);
      return;
    }
    // 后端在专辑已不在曲库时会返回 versions=null；直接读 .length 会抛
    // “Cannot read properties of null (reading 'length')”，这里统一兜成空数组。
    const versions = Array.isArray(d && d.versions) ? d.versions : [];
    const artistAlbums = Array.isArray(d && d.artist_albums) ? d.artist_albums : [];
    const localCount = Number((d && d.local_count) || 0);
    const cur = d.current && d.current.name || "";
    const pickVersion = async (v) => {
      // 连点不同版本会并发发多个 /api/album/name，最终存下哪个取决于服务端完成顺序，
      // 不一定是用户最后点的那个。提交期间把所有候选按钮一起禁用。
      const btns = $$("#modalBody [data-pick], #modalBody [data-manual], #vTrackFallback");
      if (btns.some(b => b.disabled)) return;
      btns.forEach(b => { b.disabled = true; });
      try {
        toast(tr("正在记录平台专辑匹配…"));
        const r = await api("/api/album/name", { method: "POST", body: JSON.stringify({
          album_id: albumId, name: v.name, artist: v.artist, year: v.year,
          source: v.source, album_meta_id: v.id, tracks_total: v.tracks_total,
          score: v.score || 0, title_rate: v.title_rate || 0,
          download: false,
        }) });
        if (!isCurrentModalRequest(request)) return;
        hideModal();
        const afterClose = modalRequestSeq;
        await loadLibrary(); renderMain();
        const base = tr("已设为「{name}」{year}{songs}", {
          name: v.name,
          year: v.year ? tr("（{year}）", { year: v.year }) : "",
          songs: r.songs ? tr(" · 平台曲目 {n}", { n: r.songs }) : "",
        });
        toast(base);
        // 曲库刷新期间若已打开其它弹窗，旧选版流程不得再抢回弹窗。
        if (!q2.matchOnly && afterClose === modalRequestSeq) previewAlbumDownload(albumId, {});
      } catch (e) {
        toast(tr("设置失败：{error}", { error: e.message }), "err");
        if (isCurrentModalRequest(request)) btns.forEach(b => { b.disabled = false; });
      }
    };
    let html = "";
    if (d.error) html += `<div class="empty">${esc(trApi(d))}</div>`;
    html += versionSearchHtml({
      name: q2.album_name || d.query || d.hint || al.name || "",
      artist: q2.artist || d.artist || al.artist || "",
      platforms: q2.platforms || "all",
    });
    if (!versions.length) {
      html += `<div class="empty">${tr("没找到名字对得上的专辑，上面可以手动改名字再查一次；也可以不走专辑匹配，直接按这张专辑的曲目逐首查询并下载歌词。")}
        <div style="margin-top:10px"><button class="btn small primary" id="vTrackFallback">${tr("按单曲逐首匹配歌词")}</button></div></div>`;
    }
    html += versions.map((v, i) => {
      const hitLine = v.has_detail
        ? tr("本地命中 {hits}/{local} 首 · 平台共 {total} 首", { hits: v.title_hits, local: localCount, total: v.tracks_total })
        : tr("平台未提供曲目列表（仅按名字与曲目数估算，平台 {total} 首）", { total: v.tracks_total });
      const diff = (v.songs_only_local || []).length
        ? `<div class="hint">${tr("本地多出（平台这张没有）：{names}", { names: esc(v.songs_only_local.join("、")) })}</div>` : "";
      const miss = (v.songs_only_remote || []).length
        ? `<div class="hint muted">${tr("平台多出（本地缺）：{names}", { names: esc(v.songs_only_remote.join("、")) })}</div>` : "";
      const isCur = cur && cur === v.name;
      return `<div class="cand ${i === 0 ? "rec" : ""}">
        <div class="cand-head">
          <span class="src">${esc((v.sources && v.sources.length > 1 ? v.sources : [v.source]).join(" + "))}</span>
          ${i === 0 ? `<span class="rec-tag">${tr("推荐")}</span>` : ""}
          ${v.match_by === "tracks" ? `<span class="tag ok">${tr("按曲目表识别")}</span>` : ""}
          ${isCur ? `<span class="tag ok">${tr("当前")}</span>` : ""}
          <h4>${esc(v.name)}</h4>
          <span class="muted">${esc(v.artist)}${v.year ? " · " + v.year : ""}</span>
          <span class="score">${tr("匹配 {score} · 曲目 {n}", { score: `<b>${v.score}</b>`, n: v.tracks_total })}</span>
        </div>
        <div class="reasons"><span class="reason">${esc(hitLine)}</span></div>
        ${diff}${miss}
        <div class="preview">${esc((v.songs_sample || []).join(" / "))}</div>
        <div class="cand-foot">
          <button class="btn small primary" data-pick="${i}">${isCur ? tr("仍用这张") : (q2.matchOnly ? tr("用这张匹配") : tr("选这张并预览"))}</button>
        </div>
      </div>`;
    }).join("");
    const others = artistAlbums.filter(a => !versions.some(
      v => String(v.id) === String(a.id) && v.source === a.source));
    if (others.length) {
      html += `<h4 class="modal-sec">${tr("该歌手的其它专辑（点「指定」直接拿来匹配本专辑）")}</h4>`
        + others.map((a, i) => `<div class="cand compact">
            <div class="cand-head"><span class="src">${esc(a.source)}</span>
              <h4>${esc(a.name)}</h4>
              <span class="muted">${esc(a.artist || "")}${a.year ? " · " + a.year : ""}${a.size ? tr(" · {n} 首", { n: a.size }) : ""}</span>
            </div>
            <div class="cand-foot"><button class="btn small ghost" data-manual="${i}">${tr("指定")}</button></div>
          </div>`).join("");
    }
    html += `<div class="hint">${tr("同一张专辑的白金版/豪华版/再版曲目数不同，按上面「本地命中」挑最贴合的即可。")}${q2.matchOnly ? tr("选定后只记住平台专辑和曲目表，不下载歌词；需要歌词再点「预览补缺 / 整张预览」。") : tr("选定后进入下载预览，确认后才写盘。")}</div>`;
    $("#modalBody").innerHTML = html;
    bindVersionSearch(albumId, q2);
    const fbBtn = $("#vTrackFallback");
    if (fbBtn) fbBtn.addEventListener("click", () => {
      hideModal();
      fallbackAlbumTracks([albumId]);
    });
    $$("#modalBody [data-pick]").forEach(b => b.addEventListener("click", () =>
      pickVersion(versions[Number(b.getAttribute("data-pick"))] || {})));
    $$("#modalBody [data-manual]").forEach(b => b.addEventListener("click", () => {
      const a = others[Number(b.getAttribute("data-manual"))];
      pickVersion({ name: a.name, artist: a.artist, year: a.year, source: a.source,
                    id: a.id, tracks_total: a.size || 0, score: 0, title_rate: 0 });
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = versionSearchHtml({
      name: q2.album_name || al.name || "",
      artist: q2.artist || al.artist || "",
      platforms: q2.platforms || "all",
    }) + `<div class="empty">${tr("版本查询失败：{error}", { error: esc(e.message) })}</div>`;
    bindVersionSearch(albumId, q2);
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { openVersions });
