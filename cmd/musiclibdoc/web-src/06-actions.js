
function trackById(id) {
  for (const a of (S.lib.albums || [])) {
    const t = (a.tracks || []).find(x => x.id === id);
    if (t) return t;
  }
  return S.tracks[id] || { id };
}

async function inlineWrite(tid) {
  const t = trackById(tid);
  if (!t) return;
  if (!(t.lrc_name || t.lrc_path)) {
    toast(tr("这首没有同名 .lrc，没有可写入的歌词：先下载或导入一份 .lrc"), "err");
    return;
  }
  if (t.tag_writable === false) {
    toast(tr("这个音频格式暂不支持写入内嵌歌词（支持 FLAC / MP3），可以改用「导出 lrc」反向同步"), "err");
    return;
  }
  const dry = dryRunNow();
  const hasInline = !!t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch");
  confirmDo(tr("写入音频内嵌歌词"),
    `${hasInline ? tr("音频<b>已有内嵌歌词</b>，本次会替换它。") : tr("音频<b>目前没有内嵌歌词</b>，本次会新写入一份。")}<br>
     ${tr("写入内容 = 当前同名 .lrc（{name}）：所有键名里带 LYRIC 的字段（LYRICS、LYRIC、UNSYNCEDLYRICS、SYNCEDLYRICS、自定义 LYRICS-* 等）全部清掉，最后只保留一份 LYRICS。作词人 LYRICIST 属于人员信息，会保留。", { name: `<code>${esc(t.lrc_name || "")}</code>` })}<br>
     ${tr("写入前会先在原目录留底，写完读回校验，校验不过自动还原；写入中途中断不会写坏原文件，通过后留底即删。")}<br>
     ${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检，不会真的写入。")}</span>` : ""}`,
    tr("确认写入"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["write_inline_lyrics"],
            force_actions: ["write_inline_lyrics"], force: true,
            overwrite: true, title: tr("写入音频内嵌歌词") })),
        });
        if (r && r.id) watchJob(r);
        toast(tr("已提交：写入音频内嵌歌词"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

async function inlineExport(tid) {
  const t = trackById(tid);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const dry = dryRunNow();
  confirmDo(tr("内嵌歌词导出为 .lrc"),
    `${tr("将把音频里内嵌的歌词导出成与音频同名的 .lrc。")}
     ${hasLrc ? `<br><strong style="color:var(--amber)">${tr("同名 .lrc「{name}」已存在，继续会覆盖它", { name: esc(t.lrc_name || "") })}</strong>${tr("（覆盖前自动备份原文件）。")}`
             : `<br>${tr("当前没有同名 .lrc，会新建一份。")}`}
     <br>${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检。")}</span>` : ""}`,
    hasLrc ? tr("确认覆盖并导出") : tr("确认导出"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["export_inline_lyrics"],
            overwrite: true, title: tr("内嵌歌词导出") })),
        });
        if (r && r.id) watchJob(r);
        toast(tr("已提交：内嵌歌词导出"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

async function flagTrack(id, flag, value) {
  try {
    const r = await api("/api/track/flag", {
      method: "POST", body: JSON.stringify(withDryRun({ id, flag, value }))
    });
    toast(r.message_code
      ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
      : (trServer(r.message) || tr("已更新标记")), "ok");
    if (r.track) patchLocalTrack(r.track);
    if (S.view === "detail") renderDetail();
    renderMain();
    refreshData();
  } catch (e) {
    toast(tr("标记失败：{error}", { error: e.message }), "err");
  }
}

function localActionsFor(track) {
  const acts = new Set();
  // 「修复」只做本地确定性改动：下载/替换歌词属于下载确认流程，不能混进来。
  // manual 的问题（内嵌写入 / 内嵌导出）也不进「修复」，必须单独确认。
  (track.issues || []).forEach(i => {
    if (!i.fix || i.manual) return;
    if (i.fix === "download_lyric" || i.fix === "replace_lyric") return;
    acts.add(i.fix);
  });
  if (!S.config.rename_audio_with_lrc) acts.delete("rename_audio");
  return Array.from(acts);
}

function hasFixable(track) {
  // 「重命名音频」开关没开时不算可修复：后端本来就会跳过它，
  // 按钮却还能点，点了只会在明细里留一条 skipped，很容易让人以为点了没生效。
  // manual 的内嵌动作也不进这里：它们有独立按钮，要单独确认。
  return (track.issues || []).some(i => i.fix && i.fix !== "download_lyric" && i.fix !== "replace_lyric" && !i.manual
    && !(i.fix === "rename_audio" && !S.config.rename_audio_with_lrc));
}

function dryRunNow() {
  // 以页面勾选框为准：以前任务只读 S.dryRun，勾选/取消的事件一旦没同步，
  // 就会出现「没勾选仅预检、结果却还是仅预检没写入」。
  const el = $("#dryRun");
  return el ? !!el.checked : !!S.dryRun;
}

function withDryRun(body) {
  // 必须显式传：后端 /api/fix 等接口默认是预检，
  // 以前不勾「仅预检不写入」时不带这个字段 → 后端按预检跑，界面却提示修复成功。
  body.dry_run = dryRunNow();
  // 所有写歌词的接口统一带上当前简繁/中英/抬头设置，避免手动与自动各走一套。
  if (S.zhMode) body.zh = S.zhMode;
  if (S.bi) body.bi = S.bi;
  if (!("fill_meta" in body)) body.fill_meta = true;
  return body;
}

// 任务条已经嵌进正文（不再是底部浮层），正文不再需要为它预留高度。
function syncJobbarSpace() {
  document.documentElement.style.setProperty("--jobbar-h", "0px");
}

async function startJob(promise, desc, onDone) {
  try {
    const job = await promise;
    if (job && job.id) watchJob(job, false, onDone);
    return job;
  } catch (e) {
    toast(tr("{desc}：{error}", { desc, error: e.message }), "err");
  }
}

// 查询类任务（候选/专辑版本/下载预览）提交后秒回，结果放在 job.summary。
// 这个函数提交任务、等它跑到终态，再把 summary 交给调用方渲染弹窗。
// 与通用的 watchJob 不同：它返回 Promise，便于沿用原有的 async/await 渲染流程。
function runQueryJob(promise, desc, request) {
  return new Promise((resolve) => {
    promise.then(job => {
      if (!job || !job.id) return resolve({ __error__: tr("{desc}：任务未创建", { desc }) });
      // 弹窗在任务创建前就已关闭：立刻取消，别让任务条空转。
      if (request && !isCurrentModalRequest(request)) {
        api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: job.id }) }).catch(() => {});
        return resolve({ __error__: tr("任务已取消") });
      }
      trackModalJob(request, job.id);
      watchJob(job, true, (j) => {
        if (j.status === "error") {
          const logs = j.logs || [];
          const last = [...logs].reverse().find(l => l.level === "error" || l.l === "error");
          resolve({ __error__: tr((last && (last.m || last.message || last.msg)) || j.stage || j.message || tr("{desc}：任务失败", { desc })) });
        } else if (j.status === "cancelled") {
          resolve({ __error__: tr("任务已取消") });
        } else {
          resolve(j.summary || {});
        }
      });
    }).catch(e => resolve({ __error__: tr("{desc}：{error}", { desc, error: e.message }) }));
  });
}

async function resolveAlbums(ids, force) {
  if (!ids.length) return toast(tr("请先选择专辑"), "err");
  // 改为后台任务：后端在单次请求里串行访问外部平台，专辑多时会被飞牛网关
  // 超时掐断（504），前端拿到的不是 JSON 而是网关错误页。任务化后接口秒回，
  // 进度在任务条显示，完成提示由 watchJob 按 summary 定制。
  await startJob(api("/api/albums/resolve", {
    method: "POST",
    body: JSON.stringify({ album_ids: ids, force: !!force }),
  }), tr("自动匹配专辑"));
}

/* 专辑级匹配不到时的兜底：按专辑范围逐首检索候选，只补缺歌词，已有 .lrc 一律保留。 */
async function fallbackAlbumTracks(albumIds) {
  if (!albumIds || !albumIds.length) return;
  try {
    await startJob(api("/api/download", {
      method: "POST",
      body: JSON.stringify(withDryRun({ album_ids: albumIds, mode: "missing" })),
    }), tr("单曲匹配歌词"));
  } catch (e) {
    toast(tr("单曲匹配提交失败：{error}", { error: e.message }), "err");
  }
}

async function verifyContent(ids, trackIds) {
  try {
    const body = trackIds && trackIds.length ? { ids: trackIds } : (ids && ids.length ? { album_ids: ids } : {});
    const job = await api("/api/verify", {
      method: "POST",
      body: JSON.stringify(body),
    });
    if (job && job.id) watchJob(job);
  } catch (e) {
    toast(e.message, "err");
  }
}

async function quickFix(codes, ids, extra, trackIds) {
  const scope = {};
  if (trackIds && trackIds.length) scope.ids = trackIds;
  else if (ids && ids.length) scope.album_ids = ids;
  else if (S.selArtists.size) scope.artist_ids = Array.from(S.selArtists);
  // 显式传当前勾选状态：漏传时后端一键修复默认预检，看起来就是「没勾也写不进去」
  scope.dry_run = dryRunNow();
  scope.zh = S.zhMode || "off";
  scope.bi = S.bi || "std";
  scope.fill_meta = true;
  if (extra) Object.assign(scope, extra);
  const body = Array.isArray(codes) ? Object.assign({ codes }, scope) : Object.assign({ code: codes }, scope);
  try {
    const job = await api("/api/fix/quick", {
      method: "POST", body: JSON.stringify(body),
    });
    if (job && job.id) watchJob(job);
  } catch (e) {
    toast(e.message, "err");
  }
}

async function batchFixTracks(codes, onlyIds) {
  const ids = onlyIds || selectedTrackIds();
  if (!ids.length) return toast(tr("先勾选或全选曲目"), "err");
  await quickFix(codes, [], { zh: S.zhMode }, ids);
}

async function batchFixAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const albums = (S.lib.albums || []).filter(a => ids.includes(a.id));
  const tids = [];
  const failed = [];
  for (const al of albums) {
    await ensureAlbumTracks(al.id);
    // 读不出曲目不能当「没有问题」跳过：那样会在用户不知情时只修一半专辑。
    if (!Array.isArray(al.tracks)) { failed.push(al.name || al.id); continue; }
    al.tracks.forEach(t => {
      if (localActionsFor(t).length) tids.push(t.id);
    });
  }
  if (failed.length) {
    const shown = failed.slice(0, 3).join("、") + (failed.length > 3 ? "…" : "");
    return toast(tr("有 {n} 张专辑的曲目读取失败（{shown}），本次未提交修复；请稍后重试或刷新曲库", { n: failed.length, shown }), "err");
  }
  if (!tids.length) return toast(tr("选中的专辑没有可本地修复的问题"));
  // 不再把整张专辑的动作并集发给后端：每首歌按自己的 issue 决定修复动作，
  // 避免一首歌的 replace_lyric 被套到整张专辑。
  await startJob(api("/api/fix", {
    method: "POST", body: JSON.stringify(withDryRun({ ids: tids }))
  }), tr("批量修复"));
}

async function matchAlbums(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const unmatched = ids.map(albumById).filter(al => al && !albumIsMatched(al)).map(al => al.id);
  if (!unmatched.length) {
    return toast(tr("已匹配{platform} · {name}；要换版本请用「手动匹配专辑」", { platform: albumPlatformLabel(albumById(ids[0])), name: (albumById(ids[0]) && albumById(ids[0]).name) || "" }));
  }
  // 卡片「匹配专辑」= 自动匹配逻辑：不再先弹版本列表，直接搜最佳结果并记录。
  await resolveAlbums(unmatched, true);
}

// 「待确认」徽标旁的一键确认：直接采用自动匹配留下的建议版本，
// 只写专辑映射（manual=true），不下载歌词、不写标签。
async function confirmAlbumSuggestion(al) {
  if (!al || al.state !== "review" || !al.suggest) return toast(tr("没有可确认的建议版本"), "err");
  if (!al.platform_id || !al.name_source) {
    return toast(tr("建议版本缺少平台信息，请点「手动选版本」重新选一次"), "err");
  }
  try {
    await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: al.id,
      name: al.suggest,
      artist: al.artist || "",
      year: al.year || 0,
      source: al.name_source,
      album_meta_id: al.platform_id,
      tracks_total: al.tracks_total || 0,
      score: al.meta_score || 0,
      title_rate: al.title_rate || 0,
      download: false,
    }) });
  } catch (e) {
    // 提交阶段失败：服务端确实没改成。
    return toast(tr("确认失败：{error}", { error: e.message || tr("请求失败") }), "err");
  }
  toast(tr("已确认匹配「{name}」", { name: al.suggest }));
  try {
    await loadLibrary();
    renderMain();
  } catch (e) {
    // 已经写入成功，只是列表没刷新出来：不要报「确认失败」让人重复点。
    toast(tr("已确认匹配，但刷新列表失败，请刷新页面查看"), "warn");
  }
}

async function autoProcessAlbums(ids, label) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  const body = withDryRun({
    local_fix: true,
    download: true,
    tag_fix: false,
    album_match: true,
    instrumental: true,
    fill_meta: true,
    zh_convert: S.zhMode === "t2s",
    zh: S.zhMode,
    bi: S.bi || "std",
    album_ids: ids,
    title: label || tr("自动处理（{n} 张专辑）", { n: ids.length }),
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label || tr("自动处理 {n} 张专辑", { n: ids.length }));
}

async function previewAlbumTags(albumId) {
  const found = (S.lib.albums || []).find(a => a.id === albumId);
  if (!found) return toast(tr("专辑不存在"), "err");
  // 首屏是骨架数据（不带 tracks），直接在卡片上点「刮削标签」会拿到空曲目表，
  // 提交后写入 0 首还不报错。预览前先按 album_id 补拉一次曲目。
  const al = (await ensureAlbumTracks(albumId)) || found;
  let d;
  try {
    d = await api("/api/album/tag/preview?album_id=" + encodeURIComponent(albumId));
  } catch (e) {
    return toast(tr("读取刮削结果失败：{error}", { error: e.message }), "err");
  }
  openAlbumTagPreview(al, d);
}

async function scrapeAlbumTags(ids) {
  if (!ids.length) return toast(tr("请先勾选专辑"), "err");
  // 单张专辑先展示刮削结果，用户确认/修改后再写；批量仍走原来的直接刮削。
  if (ids.length === 1) return previewAlbumTags(ids[0]);
  const label = tr("刮削标签与封面（{n} 张专辑）", { n: ids.length });
  // 必须走 withDryRun：勾了「仅预检不写入」时后端 tag_fix 默认仍会真写标签和封面。
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, album_ids: ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

async function scrapeTrackTags(idOrIds) {
  const ids = Array.isArray(idOrIds) ? idOrIds : (idOrIds ? [idOrIds] : []);
  if (!ids.length) return;
  const label = tr("刮削标签与封面（{n} 首）", { n: ids.length });
  const body = withDryRun({
    local_fix: false, download: false, tag_fix: true, album_match: true,
    instrumental: false, fill_meta: true, ids, title: label,
  });
  await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), label);
}

// 专辑版本弹窗的手动查询条：失败时也要保留，用户能直接改名字重试。
function versionSearchHtml(v) {
  const q = v || {};
  const plat = ["all", "qq", "netease"].includes(q.platforms) ? q.platforms : "all";
  return `<div class="vsearch">
    <div class="hint">${tr("名字不对、或者平台上换了名字？直接改下面两个框，手动再查一次（留空 = 用本地标签里的名字）。")}</div>
    <div class="vsearch-row">
      <label class="vfield"><span class="vlabel">${tr("专辑名")}</span><input id="mVName" type="text" placeholder="${tr("专辑名，如 光辉岁月-二十周年精选")}" value="${esc(q.name || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("歌手")}</span><input id="mVArtist" type="text" placeholder="${tr("歌手，如 BEYOND")}" value="${esc(q.artist || "")}"></label>
      <label class="vfield"><span class="vlabel">${tr("查询平台")}</span><select id="mVPlat">
        <option value="all"${plat === "all" ? " selected" : ""}>${tr("两个平台都查")}</option>
        <option value="qq"${plat === "qq" ? " selected" : ""}>${tr("只查 QQ音乐")}</option>
        <option value="netease"${plat === "netease" ? " selected" : ""}>${tr("只查 网易云")}</option>
      </select></label>
      <button class="btn small primary" id="mVGo">${tr("手动查询")}</button>
    </div>
  </div>`;
}

function bindVersionSearch(albumId, q2) {
  const goBtn = $("#mVGo");
  if (!goBtn) return;
  goBtn.addEventListener("click", () => {
    const name = ($("#mVName") && $("#mVName").value || "").trim();
    const who = ($("#mVArtist") && $("#mVArtist").value || "").trim();
    const plat = ($("#mVPlat") && $("#mVPlat").value) || "all";
    if (!name && !who) return toast(tr("先填一个专辑名或歌手名"), "err");
    openVersions(albumId, { album_name: name, artist: who, platforms: plat, matchOnly: q2.matchOnly });
  });
  ["mVName", "mVArtist"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") goBtn.click(); });
  });
}

// 取消专辑的平台匹配：只清匹配元数据，不动音频标签/歌词/扫描分组。
// 若这张卡是同平台合并出来的，把被合并的 album_id 一起清掉，否则其中一张
// 仍留着旧匹配，重新打开又会合回来。
async function unmatchAlbum(al) {
  if (!al) return;
  const ids = [al.id].concat((al.merged_ids || []).map(String).filter(Boolean));
  confirmDo(tr("取消匹配"), tr("确定取消「{name}」的平台匹配吗？<br>只清除平台映射，恢复为未匹配状态；<b>不会</b>改动音频标签、歌词或已写入的封面，之后可重新选版本。", { name: esc(al.name || "") }), tr("取消匹配"), async () => {
    try {
      await api("/api/album/unmatch", { method: "POST", body: JSON.stringify({ ids }) });
    } catch (e) {
      return toast(tr("取消匹配失败：{error}", { error: e.message }), "err");
    }
    toast(tr("已取消匹配"));
    try {
      await loadLibrary();
      renderMain();
    } catch (e) {
      toast(tr("已取消匹配，但刷新列表失败，请刷新页面查看"), "warn");
    }
  });
}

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
