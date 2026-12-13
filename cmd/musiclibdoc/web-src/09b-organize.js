(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trOrganizeNote, trResponseWarning, apiErrTexts } = MLD.i18n;
/* ---------------- 自动整理：只读预览 ----------------
 * 这一步只把「待整理」目录里的文件算成目标路径，不落任何改动。
 * 结果直接铺在设置抽屉里，不弹窗——需要逐行核对规则时，表格比弹窗好用。
 */
/* 整理表单快照：预览、执行、保存共用同一份取值。
   以前预览/执行都只读已保存配置，用户改完目录/模板没点保存就直接预览，看到的是旧配置算的路径，
   只有「删除源文件」来自当前表单，很容易按旧目录搬文件。 */
function orgFormSnapshot() {
  const v = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const c = (id, def) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const cat = MLD.tools.orgCategoryTablePayload();
  return {
    inbox: v("cfgOrgInbox").trim(),
    root: v("cfgOrgRoot").trim(),
    template: v("cfgOrgTemplate").trim(),
    overwrite: v("cfgOrgOverwrite", "quality") || "quality",
    delete_source: c("cfgOrgDeleteSource", true),
    reuse_album_dir: c("cfgOrgReuseAlbum", true),
    auto_ingest: c("cfgOrgAutoIngest", false),
    auto_ingest_delay: Math.min(3600, Math.max(30, Number(v("cfgOrgAutoDelay", "120")) || 120)),
    verify_integrity: c("cfgOrgVerifyIntegrity", true),
    ffmpeg_path: v("cfgOrgFfmpegPath").trim(),
    categories: cat.categories,
    // 与保存时同一套取值：预览/执行看到的就是表格当前的样子。
    regions: MLD.tools.orgRegionsPayload(),
  };
}

/* 任务失败/取消时的统一文案：别把失败收尾成「结束了，去下一步」。 */
function jobFailText(j, what) {
  const st = (j && j.status) || "error";
  if (st === "cancelled") return tr("{what}已取消，未完成的文件保持原样", { what });
  const err = ((j && j.logs) || []).filter(l => (l.level || l.l) === "error").pop();
  const detail = err ? (err.m || err.message || err.msg || "") : "";
  const base = tr("{what}失败", { what });
  return base + (detail ? tr("：{detail}", { detail }) : tr("（详见任务日志）"));
}

// 预览过期只提示，不立刻重算：用户可能正在改路径/标签，直接重绘会吞掉输入。
let orgPreviewSeq = 0;      // 只让最后一次预览请求生效
let orgStaleMarkSeq = 0;    // 预览在途时被标过期的次数
function orgMarkPreviewStale() {
  // 即使当前还没有预览结果，也要记一次：预览请求可能正好在途，
  // 返回后要靠这个序号判断“计算期间目录变过”，不能再把结果当最新。
  orgStaleMarkSeq++;
  if (!S.orgPreviewData) return;
  S.orgPreviewStale = true;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.remove("hidden");
}
function orgClearPreviewStale() {
  S.orgPreviewStale = false;
  const bar = $("#orgPreviewStale");
  if (bar) bar.classList.add("hidden");
}

async function previewOrganize() {
  const body = $("#orgPreviewBody");
  const btn = $("#btnOrgPreview");
  const seq = ++orgPreviewSeq;
  const staleSeq = orgStaleMarkSeq;
  orgClearPreviewStale();
  if (body) body.innerHTML = `<div class="hint">${tr("正在计算目标路径…")}</div>`;
  if (btn) { btn.disabled = true; btn.textContent = tr("计算中…"); }
  try {
    const d = await api("/api/organize/preview", {
      method: "POST",
      body: JSON.stringify({ organize: orgFormSnapshot() }),
    });
    // 用户连点两次或切换参数时，旧请求回来不要覆盖新结果。
    if (seq !== orgPreviewSeq) return;
    S.orgPreviewData = d;
    // 计算期间自动入库可能已经搬走文件；那时不能把“过期”横幅关掉，
    // 否则这份刚算出来的列表会被当成最新结果。
    if (staleSeq === orgStaleMarkSeq) orgClearPreviewStale();
    else orgMarkPreviewStale();
    MLD.tools.renderToolFolders();
    renderOrganizePreview(d);
  } catch (e) {
    if (seq !== orgPreviewSeq) return;
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("预览失败"))}</div>`;
    S.orgPreviewData = { items: [], failed: true };
    MLD.tools.renderToolFolders();
  } finally {
    if (seq === orgPreviewSeq && btn) { btn.disabled = false; btn.textContent = tr("预览整理"); }
  }
}

function orgBadge(it) {
  // 缺标签的路径会落到「未知艺人 / 未知专辑」目录，先于冲突判定：
  // 否则「同名已存在」会盖掉真正的原因，看起来像只是撞了重名文件。
  if (it.blocked) {
    return `<span class="org-badge bad" title="${tr("先点「改标签」补齐缺失项")}">${tr("需先修正 · 不入库")}</span>`;
  }
  if (it.conflict === "exists") {
    if (it.verdict === "replace") return `<span class="org-badge ok">${tr("建议覆盖 · 未开放")}</span>`;
    if (it.verdict === "skip_unknown") return `<span class="org-badge warn">${tr("跳过 · 目标音质未知")}</span>`;
    if (it.verdict === "skip_lower") return `<span class="org-badge warn">${tr("跳过 · 已有更好版本")}</span>`;
    if (it.verdict === "skip") return `<span class="org-badge warn">${tr("跳过 · 不覆盖")}</span>`;
    return `<span class="org-badge warn">${tr("同名已存在")}</span>`;
  }
  if (it.conflict === "dup") return `<span class="org-badge bad">${tr("批内重复")}</span>`;
  if (it.conflict === "unknown") return `<span class="org-badge bad">${tr("需先修正 · 不入库")}</span>`;
  if (it.warn) {
    const why = (it.notes || []).join("；");
    return `<span class="org-badge warn" title="${esc(why)}">${tr("可入库 · 有小瑕疵")}</span>`;
  }
  return `<span class="org-badge ok">${tr("可入库")}</span>`;
}

// 顶部统计文案：单独成函数，手动入库后只换这一行，不用重绘整张表（别的行可能已改过路径）。
function orgPreviewMeta(d, shown) {
  const s = (d && d.summary) || {};
  const n = s.inbox_total == null ? shown : s.inbox_total;
  return `<div class="hint" id="orgPreviewMeta" style="font-size:12.5px">${tr("待整理目录共 {n} 首音频：可直接入库 {ready}，能入库但有小瑕疵 {warned}，需先修正不入库 {uncertain}，同名冲突 {conflicts}（本次一律跳过）。这是预览，没有改动任何文件。", {
    n,
    ready: s.ready || 0,
    warned: s.warned || 0,
    uncertain: s.uncertain || 0,
    conflicts: s.conflicts || 0,
  })}</div>`;
}

// 手动入库成功后同步本页状态：从预览数据里去掉这一条，并按后端同一套口径
// 重算数字。否则切左侧文件夹时会用旧数据把已入库的行画回来（看着像没入库）。
function orgDropItem(src, deletedSource) {
  const d = S.orgPreviewData;
  if (!d || !Array.isArray(d.items)) return;
  d.items = d.items.filter(x => x.src !== src);
  const s = d.summary || (d.summary = {});
  let ready = 0, warned = 0, uncertain = 0, conflicts = 0;
  for (const it of d.items) {
    if (it.conflict === "unknown") uncertain++;
    else if (it.conflict === "exists" || it.conflict === "dup") conflicts++;
    else if ((it.notes || []).length || it.dir_hint) warned++;
    else ready++;
  }
  s.total = d.items.length;
  s.ready = ready; s.warned = warned; s.uncertain = uncertain; s.conflicts = conflicts;
  // 只有真的删了源文件，待整理目录里的总数才少一首；保留源文件时它下次还会出现。
  if (deletedSource && s.inbox_total != null) s.inbox_total = Math.max(0, s.inbox_total - 1);
  const meta = $("#orgPreviewMeta");
  if (meta) meta.outerHTML = orgPreviewMeta(d, MLD.tools.toolFilteredItems(d, "organize").length);
}

// 待整理按「目标专辑目录」分组：同一张专辑的文件一次入库，不用逐首点。
function orgAlbumKey(it) {
  const dir = (it.dir || "").replace(/\\/g, "/");
  if (dir) return dir;
  const dst = (it.dst || "").replace(/\\/g, "/");
  const cut = dst.lastIndexOf("/");
  return cut > 0 ? dst.slice(0, cut) : tr("（未识别目录）");
}

function orgAlbumLabel(it) {
  if (it.album) return it.album;
  const dir = orgAlbumKey(it).replace(/\\/g, "/");
  const name = dir.split("/").filter(Boolean).pop();
  return name || tr("（未识别目录）");
}

// 只自动/批量处理「目标路径可算、不会覆盖同名」的行；缺标签和冲突留给人工。
function orgCanPlace(it) {
  if (it.blocked || it.conflict === "unknown" || it.conflict === "dup" || it.conflict === "exists") return false;
  return true;
}

function renderOrganizePreview(d) {
  const body = $("#orgPreviewBody");
  if (!body) return;
  S.orgPreviewData = d;
  const all = d.items || [];
  const items = MLD.tools.toolFilteredItems(d, "organize");
  const s = d.summary || {};
  const root = (d.root || "").replace(/\\/g, "/");
  const rel = (p) => {
    let t = (p || "").replace(/\\/g, "/");
    if (root && t.startsWith(root + "/")) t = t.slice(root.length + 1);
    return t;
  };
  const name = (p) => {
    const t = (p || "").replace(/\\/g, "/");
    return t.slice(t.lastIndexOf("/") + 1);
  };
  let html = orgPreviewMeta(d, items.length);
  for (const w of (d.warnings || [])) {
    html += `<div class="hint" style="color:#a8720a">⚠ ${esc(w)}</div>`;
  }
  const folder = MLD.tools.currentToolFolder("organize");
  if (folder) {
    html += `<div class="hint" style="font-size:12.5px">${tr("当前文件夹：{folder} · {n} 首", { folder: esc(MLD.tools.toolFolderLabel(folder)), n: items.length })}</div>`;
  }
  if (!all.length) {
    body.innerHTML = html + `<div class="hint">${tr("待整理目录里没有可整理的音频文件。")}</div>`;
    return;
  }
  if (!items.length) {
    body.innerHTML = html + `<div class="hint">${tr("这个文件夹里没有可整理的音频。")}</div>`;
    return;
  }
  html += `<table class="org-table"><thead><tr><th style="width:20%">${tr("源文件")}</th><th>${tr("目标路径（可改）")}</th><th style="width:13%">${tr("判定")}</th><th style="width:15%">${tr("操作")}</th></tr></thead><tbody>`;
  // 按专辑分组：组头一行显示整张统计与「整张入库」，下面仍是可逐条改的明细。
  const shown = items.slice(0, 200);
  const groups = [];
  const groupIndex = new Map();
  for (const it of shown) {
    const key = orgAlbumKey(it);
    let g = groupIndex.get(key);
    if (!g) {
      g = { key, label: orgAlbumLabel(it), items: [], ok: 0, skip: 0 };
      groupIndex.set(key, g);
      groups.push(g);
    }
    g.items.push(it);
    if (orgCanPlace(it)) g.ok++; else g.skip++;
  }
  for (const g of groups) {
    html += `<tr class="org-album-row"><td colspan="4" style="background:rgba(127,127,127,.07);padding:8px 10px">`
      + `<b>${esc(g.label)}</b> <span class="hint" style="font-size:12px">${tr("共 {n} 首 · 可入库 {ok}", { n: g.items.length, ok: g.ok })}${g.skip ? tr(" · 跳过 {n}", { n: g.skip }) : ""}</span>`
      + `<button class="mini" style="margin-left:10px" data-orgalbum="${esc(g.key)}" data-orgalbumname="${esc(g.label)}"${g.ok ? "" : " disabled"}>${tr("整张入库")}</button>`
      + (g.items.length > 1
        ? `<button class="mini" style="margin-left:6px" data-orgalbumtag="${esc(g.key)}" data-orgalbumtaglabel="${esc(g.label)}">${tr("批量改标签")}</button>`
        : "")
      + `</td></tr>`;
    for (const it of g.items) {
      // 冲突原因和标签缺项是两件事，都要显示：以前 reason 把 notes 顶掉，
      // 撞了同名文件的行就看不到「标签缺专辑/艺人/标题」。
      const notes = (it.notes || []).length ? (it.notes || []).join("；") : "";
      const noteText = [it.reason, notes].filter(Boolean).join("；");
      const note = noteText
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px">${esc(noteText)}</div>`
        : "";
      // 目录重名比文件重名更隐蔽：库里同一张专辑已经有目录，模板只是年份写法不同，
      // 整理完就变成两个目录。这里必须显式提示，不能靠用户自己发现。
      const hint = it.dir_hint ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#a8720a">⚠ ${esc(it.dir_hint)}</div>` : "";
      // 复用了库里已有目录：这是「好事」，但用户得知道文件没进按模板算出的新目录。
      const reuse = it.reused
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#2f7a3e">${tr("已复用库里已有目录「{dir}」", { dir: esc(it.reused) })}</div>`
        : "";
      // 随行文件：歌词与封面会跟着一起进库。提前写出来，免得入完发现「怎么没有封面」。
      const side = (it.lyric || it.cover)
        ? `<div class="hint" style="font-size:11.5px;margin-top:2px;color:#3a6ba5">${tr("随行：{list}", {
          list: [it.lyric ? tr("歌词 {name}", { name: it.lyric }) : "", it.cover ? tr("封面 {name}", { name: it.cover }) : ""].filter(Boolean).map(esc).join(" · "),
        })}</div>`
        : "";
      // 手动入库：路径是输入框，人可以直接改（比如标签算出来的专辑名不对，
      // 但你知道该放哪）。改完点「入库」按你给的路径走，服务端还会再校验一次。
      // blocked 优先于冲突：缺标题/专辑/艺人会落到「未知…」目录，哪怕目标正好
      // 撞了同名文件也不给入库入口，只留「改标签」。
      const blocked = !!it.blocked || it.conflict === "unknown" || it.conflict === "dup";
      const exists = it.conflict === "exists";
      const btn = blocked
        ? `<button class="mini" disabled title="${tr("先点左侧「改标签」补齐缺失项")}">${tr("需先修正")}</button>`
        : `<button class="mini" data-orgsrc="${esc(it.src)}" data-orgov="${exists ? 1 : 0}">${exists ? tr("覆盖入库") : tr("入库")}</button>`;
      html += `<tr><td>${esc(name(it.src))}</td>`
        + `<td><input class="org-dst" spellcheck="false" value="${esc(it.dst)}"${blocked ? " readonly" : ""}>${side}${note}${hint}${reuse}<div class="hint org-res"></div></td>`
        + `<td>${orgBadge(it)}</td><td class="org-ops">`
        + `<button class="mini" data-orgtag="${esc(it.src)}">${tr("改标签")}</button>${btn}</td></tr>`;
    }
  }
  html += '</tbody></table>';
  if (items.length > 200) html += `<div class="hint">${tr("表格只显示前 200 首，本次共 {n} 首。", { n: items.length })}</div>`;
  if (s.truncated) html += `<div class="hint">${tr("待整理目录里的文件超过预览上限，只算了一部分。")}</div>`;
  body.innerHTML = html;
}


/* 待整理目录里的文件还不在库里，走不了库内批量改标签；
 * 这里直接写源文件的标签，保存后自动重新预览，目标路径按新标签重算。 */
function openOrgTagEditor(src) {
  const it = ((S.orgPreviewData && S.orgPreviewData.items) || []).find(x => x.src === src);
  if (!it) {
    toast(tr("这条预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const val = (x) => esc(x == null ? "" : String(x));
  const base = it.src.replace(/\\/g, "/").split("/").pop() || it.src;
  MLD.ui.showModal(tr("修改标签"), base, `
    <div class="hint">${tr("只改这个文件的标签，不动它当前的位置；保存后会自动重新预览，目标路径按新标签重算。框里的值可能是自动推断出来的（文件名、目录名、专辑艺人），确认无误可直接采用。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="orgTagTitle" type="text" value="${val(it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="orgTagArtist" type="text" value="${val(it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="orgTagAlbumArtist" type="text" value="${val(it.album_artist || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="orgTagAlbum" type="text" value="${val(it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgTagYear" type="text" placeholder="${tr("如 2004，留空清除")}" value="${val(it.year)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="orgTagTrack" type="text" placeholder="${tr("如 03，留空清除")}" value="${val(it.track)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgTagDisc" type="text" placeholder="${tr("如 1，留空清除")}" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="orgTagCancel">${tr("取消")}</button><button class="btn primary" id="orgTagSave">${tr("保存标签")}</button>`);
  $("#orgTagCancel").addEventListener("click", () => MLD.ui.hideModal());
  $("#orgTagSave").addEventListener("click", async () => {
    const btn = $("#orgTagSave");
    btn.disabled = true;
    const body = {
      src: it.src,
      title: $("#orgTagTitle").value.trim(),
      artist: $("#orgTagArtist").value.trim(),
      album_artist: $("#orgTagAlbumArtist").value.trim(),
      album: $("#orgTagAlbum").value.trim(),
      year: $("#orgTagYear").value.trim(),
      track: $("#orgTagTrack").value.trim(),
      disc: $("#orgTagDisc").value.trim(),
    };
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      MLD.ui.hideModal();
      toast(tr("标签已保存，正在按新标签重新预览"));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

/* 同一张专辑批量改公共标签：专辑名、专辑艺人、年份、碟号等一次写进整组。
 * 标题和音轨号是每首独立的，不在这里批量覆盖；需要时仍用行内「改标签」。
 * 留空的字段表示不改，避免把合辑里不同的演唱者强行统一。 */
function openOrgAlbumTagEditor(key, label) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  if (!all.length) {
    toast(tr("这组预览已经过期，请重新预览后再改"), "warn");
    return;
  }
  const first = all[0] || {};
  const val = (x) => esc(x == null ? "" : String(x));
  let coverData = "";
  MLD.ui.showModal(tr("批量修改标签"), tr("{label} · {n} 首", { label, n: all.length }), `
    <div class="hint">${tr("下面填了值的字段会写入这组全部 {n} 首；留空表示保持每首原样。同一张专辑的艺术家、专辑艺术家、专辑名和图片通常一致，可以在这里一次改好；标题和音轨号仍按每首保留。", { n: all.length })}</div>
    <div class="tag-form">
      <label class="vfield"><span class="vlabel">${tr("艺术家")}</span><input id="orgBatchArtist" type="text" placeholder="${val(first.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺术家")}</span><input id="orgBatchAlbumArtist" type="text" placeholder="${val(first.album_artist || first.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑名")}</span><input id="orgBatchAlbum" type="text" placeholder="${val(first.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("年份")}</span><input id="orgBatchYear" type="text" placeholder="${tr("如 {year}，留空不改", { year: val(first.year || 2024) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="orgBatchDisc" type="text" placeholder="${tr("如 {disc}，留空不改", { disc: val(first.disc || 1) })}"></label>
      <label class="vfield"><span class="vlabel">${tr("流派")}</span><input id="orgBatchGenre" type="text" placeholder="${tr("留空不改")}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑图片")}</span><input id="orgBatchCover" type="file" accept="image/*"><span id="orgBatchCoverName" class="hint" style="font-size:12px"></span></label>
    </div>
    <img id="orgBatchCoverPreview" alt="${tr("新封面预览")}" style="display:none;max-width:140px;max-height:140px;margin-top:8px;border-radius:6px">
    <div class="hint" style="margin-top:8px">${tr("保存后会直接改写这些源文件的标签和封面，然后自动重新预览；目标路径按新标签重算。不选封面就保持每首原封面。")}</div>`,
  `<button class="btn ghost" id="orgBatchTagCancel">${tr("取消")}</button><button class="btn primary" id="orgBatchTagSave">${tr("保存到整组")}</button>`);
  $("#orgBatchTagCancel").addEventListener("click", () => MLD.ui.hideModal());
  $("#orgBatchCover").addEventListener("change", () => {
    const f = $("#orgBatchCover").files[0];
    const p = $("#orgBatchCoverPreview");
    const name = $("#orgBatchCoverName");
    coverData = "";
    if (p) { p.style.display = "none"; p.removeAttribute("src"); }
    if (name) name.textContent = "";
    if (!f) return;
    if (!f.type || !f.type.startsWith("image/")) {
      toast(tr("请选择图片文件"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    if (f.size > 12 * 1024 * 1024) {
      toast(tr("封面原图不能超过 12 MB"), "warn");
      $("#orgBatchCover").value = "";
      return;
    }
    const fr = new FileReader();
    fr.onload = () => {
      coverData = String(fr.result || "");
      if (p) { p.src = coverData; p.style.display = "block"; }
      if (name) name.textContent = f.name;
    };
    fr.onerror = () => toast(tr("读取封面图片失败"), "err");
    fr.readAsDataURL(f);
  });
  $("#orgBatchTagSave").addEventListener("click", async () => {
    const btn = $("#orgBatchTagSave");
    const fields = {
      artist: $("#orgBatchArtist").value.trim(),
      album_artist: $("#orgBatchAlbumArtist").value.trim(),
      album: $("#orgBatchAlbum").value.trim(),
      year: $("#orgBatchYear").value.trim(),
      disc: $("#orgBatchDisc").value.trim(),
      genre: $("#orgBatchGenre").value.trim(),
    };
    const body = { srcs: all.map(it => it.src) };
    let n = 0;
    for (const [k, v] of Object.entries(fields)) {
      if (v) { body[k] = v; n++; }
    }
    if (!n) {
      if (!coverData) {
        toast(tr("所有字段都是空的：至少填一项标签或选一张封面"), "warn");
        return;
      }
    }
    if (coverData) body.cover_data = coverData;
    btn.disabled = true;
    try {
      const d = await api("/api/organize/tags/batch", { method: "POST", body: JSON.stringify(body) });
      const updated = (d && d.updated) || 0;
      const failed = (d && d.failed) || 0;
      if (!updated) {
        const why = apiErrTexts(d, 3).join("；") || tr("没有文件写入成功");
        toast(tr("批量改标签失败：{why}", { why }), "err");
        btn.disabled = false;
        return;
      }
      MLD.ui.hideModal();
      if (failed) toast(tr("已更新 {updated} 首，{failed} 首失败：{why}", {
        updated, failed, why: apiErrTexts(d, 2).join("；"),
      }), "warn");
      else toast(tr("已更新 {n} 首的标签/封面，正在按新标签重新预览", { n: updated }));
      previewOrganize();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("批量保存标签失败"), "err");
    }
  });
}

/* ---------------- 自动整理：执行 ----------------
 * 「开始整理」是这次唯一会真正动文件的入口。提交前必须确认，因为一旦勾了
 * 删源，文件就不在原处了（虽然可从「最近入库」撤销）。
 */
/* 手动入库：单条确认。目标路径以输入框里的为准，服务端会再校验
 * 「在库内 / 扩展名一致 / 源存在」；覆盖需要显式确认，只影响这一条。
 */
async function organizeOne(src, dst, overwrite, row) {
  const res = row ? row.querySelector(".org-res") : null;
  const btn = row ? row.querySelector("[data-orgsrc]") : null;
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  if (btn) btn.disabled = true;
  if (res) { res.style.color = ""; res.textContent = tr("入库中…"); }
  try {
    const d = await api("/api/organize/one", {
      method: "POST",
      body: JSON.stringify({ src, dst, overwrite: !!overwrite, delete_source: del }),
    });
    if (d && d.status === "placed") {
      const extra = d.sidecars ? tr("，随行 {n} 个", { n: d.sidecars }) : "";
      if (res) res.textContent = tr("已入库") + extra;
      // 成功就移除这一行，避免同一首被点两次
      if (row) row.remove();
      // 预览数据也要同步：否则切左侧文件夹时旧数据会把这一行画回来。
      orgDropItem(src, del);
      if (d.integrity_warning) {
        toast(trResponseWarning(d, "integrity"), "warn");
      }
      // 文件已落位但账本没保存 = 这次入库没有撤销记录，不能说「完全成功」。
      // d.ledger_warning 只含原因（后端不再带「文件已入库，但」），这里统一补语气。
      if (d.ledger_warning) {
        toast(tr("已入库，但{warning}", { warning: trResponseWarning(d, "ledger") }), "warn");
      }
      // 手动入库会进待确认队列，侧栏数字要立刻更新。
      if (typeof MLD.intake?.loadIntakeQueue === "function") MLD.intake.loadIntakeQueue();
      return;
    }
    const why = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
    if (res) { res.style.color = "#a8720a"; res.textContent = tr("未入库：{why}", { why }); }
    if (btn) btn.disabled = false;
  } catch (err) {
    if (res) { res.style.color = "#c0392b"; res.textContent = tr("入库失败：{error}", { error: (err && err.message) || err }); }
    if (btn) btn.disabled = false;
  }
}

// 整张专辑入库：只处理目标路径可算、不会覆盖同名文件的行；缺标签/冲突跳过。
async function organizeAlbum(key, label, btn) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  const ok = all.filter(orgCanPlace);
  const skip = all.length - ok.length;
  if (!ok.length) {
    toast(tr("这张专辑没有可直接入库的曲目：先补标签或处理同名冲突"), "warn");
    return;
  }
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  const ask = tr("整张入库「{label}」\n\n可入库 {n} 首{skipPart}。", {
    label,
    n: ok.length,
    skipPart: skip ? tr("，跳过 {skip} 首（缺标签或同名冲突）", { skip }) : "",
  })
    + (del ? tr("校验通过后会删除源文件（可在「最近入库」撤销）。") : tr("源文件保留。"))
    + tr("\n\n继续？");
  if (!window.confirm(ask)) return;
  if (btn) { btn.disabled = true; btn.textContent = tr("入库中 {done}/{total}", { done: 0, total: ok.length }); }
  let done = 0, fail = 0, warn = 0;
  let firstErr = "", firstWarn = "";
  for (const it of ok) {
    const rowBtn = Array.from(document.querySelectorAll("[data-orgsrc]"))
      .find(b => b.getAttribute("data-orgsrc") === it.src);
    const row = rowBtn ? rowBtn.closest("tr") : null;
    // 批量入库也按用户当场改过的目标路径走，不能用预览时的旧值把改动吞了。
    const dstInput = row ? row.querySelector(".org-dst") : null;
    const dst = dstInput ? dstInput.value.trim() : it.dst;
    if (!dst) { fail++; if (!firstErr) firstErr = tr("目标路径为空"); continue; }
    try {
      const d = await api("/api/organize/one", {
        method: "POST",
        body: JSON.stringify({ src: it.src, dst, overwrite: false, delete_source: del }),
      });
      if (d && d.status === "placed") {
        done++;
        if (d.integrity_warning || d.ledger_warning) {
          warn++;
          if (!firstWarn) firstWarn = trResponseWarning(d, "integrity") || trResponseWarning(d, "ledger");
        }
        if (row) row.remove();
        orgDropItem(it.src, del);
      } else {
        fail++;
        if (!firstErr) firstErr = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
      }
    } catch (e) {
      fail++;
      if (!firstErr) firstErr = (e && e.message) || tr("请求失败");
    }
    if (btn) btn.textContent = tr("入库中 {done}/{total}", { done: done + fail, total: ok.length });
  }
  if (btn) btn.textContent = tr("整张入库");
  if (typeof MLD.intake?.loadIntakeQueue === "function") MLD.intake.loadIntakeQueue();
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: firstErr }) : "";
  const warnPart = warn ? tr("，{n} 首已入库但有警告：{warning}", { n: warn, warning: firstWarn }) : "";
  const skipPart = skip ? tr("，跳过 {n} 首", { n: skip }) : "";
  toast(tr("「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}", {
    label, done, failPart, warnPart, skipPart,
  }), fail || warn ? "warn" : "ok");
  // 重新算一遍预览，避免分组头统计和行数对不上。
  previewOrganize();
}

async function runOrganize() {
  const body = $("#orgRunBody");
  const btn = $("#btnOrgRun");
  const snap = orgFormSnapshot();
  const del = snap.delete_source;
  // 确认框里直接写本次真正生效的目录和模板，避免「以为按新配置搬，其实按旧的」。
  const scope = tr("本次生效：待整理 {inbox} → 音乐库 {root}；模板 {template}。\n\n", {
    inbox: snap.inbox || tr("（未填）"),
    root: snap.root || tr("（未填）"),
    template: snap.template || tr("（默认）"),
  });
  const ask = scope + (del
    ? tr("将把「待整理」目录里的文件复制到音乐库，逐个校验可读后才删除源文件。\n\n每一条落位都会记进「最近入库」，可随时撤销。是否继续？")
    : tr("将把「待整理」目录里的文件复制到音乐库，源文件保留。是否继续？"));
  if (!window.confirm(ask)) return;
  if (body) body.innerHTML = "";
  if (btn) { btn.disabled = true; btn.textContent = tr("提交中…"); }
  try {
    const d = await api("/api/organize/run", {
      method: "POST",
      body: JSON.stringify({ delete_source: del, organize: snap }),
    });
    if (d && d.job) {
      if (body) body.innerHTML = `<div class="hint">${tr("已开始整理，进度见底部任务条；完成后这里会给出统计。")}</div>`;
      MLD.jobs.watchJob(d.job, false, (j) => {
        if (body) {
          body.innerHTML = j.status === "done"
            ? orgRunSummary(j)
            : `<div class="hint" style="color:#a8720a">${esc(jobFailText(j, tr("整理")))}</div>`;
        }
        // 文件已经被搬走（删源时源文件也不在了）。旧预览里的行不能再点，
        // 清掉缓存并重算一次，目录分组/数量才和磁盘一致。
        S.orgPreviewData = null;
        orgClearPreviewStale();
        MLD.intake.loadIntakeQueue();
        if (S.toolPage === "organize") previewOrganize();
      });
    }
  } catch (e) {
    if (body) body.innerHTML = `<div class="hint" style="color:#b03030">${esc(e.message || tr("提交失败"))}</div>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("开始整理"); }
  }
}

function orgRunSummary(j) {
  const s = (j && j.summary) || {};
  const fail = (s.failed || 0) + (s.unknown || 0);
  const color = fail > 0 ? "color:#a8720a" : "";
  return `<div class="hint" style="${color}">${tr("落位 {placed} 首，跳过 {skipped} 首，失败 {failed} 首，待确认 {unknown} 首。明细见「最近入库」。", {
    placed: s.placed || 0,
    skipped: s.skipped || 0,
    failed: s.failed || 0,
    unknown: s.unknown || 0,
  })}</div>`;
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.organize。 */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, {
  orgMarkPreviewStale, orgClearPreviewStale, previewOrganize, renderOrganizePreview,
  jobFailText,
  openOrgTagEditor, openOrgAlbumTagEditor, organizeOne, organizeAlbum,
  runOrganize, orgRunSummary,
});
})(window.MLD = window.MLD || {});
