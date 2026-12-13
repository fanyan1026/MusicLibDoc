(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, toast } = MLD.core;
const { tr, apiErrTexts } = MLD.i18n;
const { selectedTracksInDir, renderTree } = MLD.tree;

const DIR_TAGS_COVER_MAX = 12 << 20; // 与后端 media.CoverEmbedMax 保持一致

function openDirTagsEditor(dir, trackIds) {
  // trackIds 来自「专辑详情 → 整张改标签」：不改用户当前勾选状态，只改这一批。
  const tracks = Array.isArray(trackIds) && trackIds.length
    ? trackIds.map(x => (typeof x === "string" ? S.tracks[x] : x)).filter(Boolean)
    : selectedTracksInDir(dir);
  if (!tracks.length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
  const folderName = MLD.tree.coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const writable = tracks.filter(t => t.tag_writable);
  const readonly = tracks.length - writable.length;
  const first = tracks[0] || {};
  const guessArtist = first.album_artist_tag || first.album_artist || first.artist || "";
  const preview = tracks.slice(0, 12).map(t => `<div class="cand-row" style="padding:3px 0">${esc(t.name || t.title || t.id)}</div>`).join("")
    + (tracks.length > 12 ? `<div class="hint muted" style="padding:3px 0">${tr("…还有 {n} 首", { n: tracks.length - 12 })}</div>` : "");
  let coverData = ""; // 选中的封面 data URL；空 = 不动封面
  MLD.ui.showModal(tr("快速修改标签"), tr("文件夹：{path}", { path: MLD.tree.coreNormPath(dir) }), `
    <div class="hint" style="font-size:13px;line-height:1.7;margin-bottom:10px">
      ${tr("已勾选 {n} 首（只改这些，不改整个文件夹），其中 {writable} 首格式支持写标签{readonlyPart}。统一写入专辑名、专辑艺人、演唱者标签，并可选统一修改专辑封面；不改每首歌的标题与音轨号。", {
        n: `<b>${tracks.length}</b>`,
        writable: `<b>${writable.length}</b>`,
        readonlyPart: readonly ? tr("，{n} 首会被跳过", { n: `<b>${readonly}</b>` }) : "",
      })}
    </div>
    <details class="hint" style="font-size:12px;margin-bottom:10px"><summary>${tr("查看将修改的曲目（{n} 首）", { n: tracks.length })}</summary><div style="max-height:160px;overflow:auto;margin-top:6px">${preview}</div></details>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑名（album）")}</span>
      <input id="dteAlbum" type="text" maxlength="200" style="width:100%" value="${esc(folderName)}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑艺人（album artist）")}</span>
      <input id="dteArtist" type="text" maxlength="200" style="width:100%" value="${esc(guessArtist)}" placeholder="${tr("留空则不改动这一项")}"></label>
    <label class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("演唱者（artist，逐首写入）")}</span>
      <input id="dtePerformer" type="text" maxlength="200" style="width:100%" value="" placeholder="${tr("留空则不改动这一项；填写后统一写入所有勾选曲目")}">
      <span class="hint muted" style="font-size:11px">${tr("目录里的曲目若没有专辑艺人标签，下次扫描会按演唱者重新投票专辑归属；同时填写「专辑艺人」可锁定分组。")}</span></label>
    <div class="vfield" style="display:block;margin-bottom:10px"><span class="vlabel">${tr("专辑封面（可选）")}</span>
      <div style="display:flex;align-items:center;gap:12px;margin-top:4px">
        <div id="dteCoverBox" style="width:72px;height:72px;border-radius:6px;border:1px solid var(--border,#d0d0d0);display:flex;align-items:center;justify-content:center;overflow:hidden;background:rgba(127,127,127,.08);flex:none">
          <span id="dteCoverEmpty" class="hint muted" style="font-size:11px;text-align:center">${tr("未选择")}</span>
          <img id="dteCoverImg" style="display:none;width:100%;height:100%;object-fit:cover">
        </div>
        <div style="display:flex;flex-direction:column;gap:6px">
          <div style="display:flex;gap:8px">
            <button type="button" class="btn small ghost" id="dteCoverPick">${tr("选择图片…")}</button>
            <button type="button" class="btn small ghost" id="dteCoverClear" style="display:none">${tr("清除")}</button>
          </div>
          <span class="hint muted" style="font-size:11px">${tr("留空则不动封面；选定后写入所有勾选曲目（jpg / png / webp，≤12MB）")}</span>
          <input id="dteCoverFile" type="file" accept="image/jpeg,image/png,image/webp" style="display:none">
        </div>
      </div></div>
    <div class="hint" style="font-size:12px;margin-top:10px">${tr("文本留空且未选封面则不写入。写入采用 staging + 校验，失败不破坏原文件；完成后会记录人工锁定，避免自动刮削再覆盖。")}</div>
    <div class="cand-foot" style="margin-top:14px">
      <button class="btn small ghost" data-dte="no">${tr("取消")}</button>
      <button class="btn small primary" data-dte="yes"${writable.length ? "" : " disabled"}>${tr("确认写入 {n} 首", { n: writable.length })}</button>
    </div>`);
  // 封面选择：本地读文件 → data URL 预览，不提前上传。
  const coverFile = $("#dteCoverFile");
  const showCover = (dataUrl) => {
    coverData = dataUrl || "";
    const img = $("#dteCoverImg"), empty = $("#dteCoverEmpty"), clear = $("#dteCoverClear");
    if (coverData) {
      img.src = coverData; img.style.display = "block"; empty.style.display = "none"; clear.style.display = "";
    } else {
      img.removeAttribute("src"); img.style.display = "none"; empty.style.display = ""; clear.style.display = "none";
      coverFile.value = "";
    }
  };
  $("#dteCoverPick").addEventListener("click", () => coverFile.click());
  $("#dteCoverClear").addEventListener("click", () => showCover(""));
  coverFile.addEventListener("change", () => {
    const f = coverFile.files && coverFile.files[0];
    if (!f) return;
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return toast(tr("只支持 jpg / png / webp 图片"), "err");
    if (f.size > DIR_TAGS_COVER_MAX) return toast(tr("图片太大（{mb}MB），上限 12MB", { mb: (f.size / 1048576).toFixed(1) }), "err");
    const rd = new FileReader();
    rd.onload = () => showCover(String(rd.result || ""));
    rd.onerror = () => toast(tr("读取图片失败"), "err");
    rd.readAsDataURL(f);
  });
  $$("#modalBody [data-dte]").forEach(b => b.addEventListener("click", async () => {
    if (b.getAttribute("data-dte") === "no") return MLD.ui.hideModal();
    if (b.disabled) return;
    const albumName = ($("#dteAlbum") || {}).value.trim() || "";
    const albumArtist = ($("#dteArtist") || {}).value.trim() || "";
    const performer = ($("#dtePerformer") || {}).value.trim() || "";
    if (!albumName && !albumArtist && !performer && !coverData) return toast(tr("专辑名、专辑艺人、演唱者、封面至少填/选一个"), "err");
    const btn = b; btn.disabled = true; const old = btn.textContent; btn.textContent = tr("写入中…");
    try {
      const payload = MLD.actions.withDryRun({ dir, ids: tracks.map(t => t.id), album_name: albumName, album_artist: albumArtist, artist: performer });
      if (coverData) {
        // 预检只需要「会有封面改动」这个事实：12MB 图 base64 后约 16MB，
        // 传一遍只为拿回“将会写入”，请求体和耗时都不划算。
        payload.has_cover = true;
        if (!payload.dry_run) payload.cover_data = coverData;
      }
      const r = await MLD.net.api("/api/tracks/tags/edit", { method: "POST", body: JSON.stringify(payload) });
      MLD.ui.hideModal();
      await MLD.library.loadLibrary();
      renderTree(); MLD.main.renderMain();
      const failed = r.failed || [];
      // 预检模式后端没写盘，必须如实说「未写入」，不能沿用「已写入」文案。
      if (r.dry_run) {
        toast(tr("预检：将写入 {n} 首（未写入）{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首会被跳过/失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      } else {
        toast(tr("已写入 {n} 首{failedPart}", {
          n: r.changed || 0,
          failedPart: failed.length ? tr("，{n} 首失败", { n: failed.length }) : "",
        }), failed.length ? "err" : "ok");
      }
      if (failed.length) MLD.ui.confirmDo(tr("部分曲目写入失败"), apiErrTexts(r, failed.length).map(x => `<div>${esc(x)}</div>`).join(""), tr("知道了"), () => {});
    } catch (e) {
      toast(tr("写入失败：{error}", { error: e.message }), "err");
      btn.disabled = false; btn.textContent = old;
    }
  }));
}

/* 目录快速改标签：批量写专辑名/艺人/封面。 */
Object.assign(MLD.tree, { openDirTagsEditor });
})(window.MLD = window.MLD || {});
