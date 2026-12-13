(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, mediaUrl, toast } = MLD.core;
const { tr, apiErrTexts } = MLD.i18n;
const { showModal, hideModal } = MLD.ui;

async function previewTrack(trackId) {
  try {
    const d = await MLD.net.api("/api/preview?track_id=" + encodeURIComponent(trackId));
    showModal(tr("歌词预览"), d.track.name, `<div class="hint">${tr("编码：{enc}{convert}", { enc: esc(d.lrc_info.encoding || tr("无歌词")), convert: d.lrc_info.needs_convert ? tr("（建议转 UTF-8）") : "" })}</div>
      <div class="preview" style="max-height:52vh">${esc(d.lrc || tr("（无歌词文件）"))}</div>
      ${S.viewer ? "" : `<div class="cand-foot"><button class="primary" id="pvEdit">${tr("编辑歌词")}</button></div>`}`);
    const editBtn = $("#pvEdit");
    if (editBtn) editBtn.addEventListener("click", () => MLD.ui.openEditor(trackId));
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

Object.assign(MLD.ui, {
  previewTrack, openTrackMetaEditor, openAlbumTagPreview,
  openMetaEditor, pickImageAsJPEG,
});
})(window.MLD = window.MLD || {});
