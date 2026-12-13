(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, apiErrTexts } = MLD.i18n;

function albumOfTrack(t) {
  if (!t) return null;
  return (S.lib.albums || []).find(a => a.id === t.album_id) || null;
}

/* 目录视图专属：只改右侧勾选的曲目（必须在当前目录内），写 album / album_artist 标签。
   预填文件夹名作专辑名、所选第一首的专辑艺人作艺人，用户确认后走后端按 id 精确写。
   2.3.14 起：支持可选统一修改专辑封面（选一张图片，写入所有勾选曲目的内嵌封面）。 */
const DIR_TAGS_COVER_MAX = 12 << 20; // 与后端 media.CoverEmbedMax 保持一致

function selectedTracksInDir(dir) {
  const inDir = new Set(tracksInDir(dir).map(t => t.id));
  return Array.from(S.selTracks).map(id => S.tracks[id]).filter(t => t && inDir.has(t.id));
}

function openDirTagsEditor(dir, trackIds) {
  // trackIds 来自「专辑详情 → 整张改标签」：不改用户当前勾选状态，只改这一批。
  const tracks = Array.isArray(trackIds) && trackIds.length
    ? trackIds.map(x => (typeof x === "string" ? S.tracks[x] : x)).filter(Boolean)
    : selectedTracksInDir(dir);
  if (!tracks.length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
  const folderName = coreNormPath(dir).split("/").filter(Boolean).pop() || dir;
  const writable = tracks.filter(t => t.tag_writable);
  const readonly = tracks.length - writable.length;
  const first = tracks[0] || {};
  const guessArtist = first.album_artist_tag || first.album_artist || first.artist || "";
  const preview = tracks.slice(0, 12).map(t => `<div class="cand-row" style="padding:3px 0">${esc(t.name || t.title || t.id)}</div>`).join("")
    + (tracks.length > 12 ? `<div class="hint muted" style="padding:3px 0">${tr("…还有 {n} 首", { n: tracks.length - 12 })}</div>` : "");
  let coverData = ""; // 选中的封面 data URL；空 = 不动封面
  MLD.ui.showModal(tr("快速修改标签"), tr("文件夹：{path}", { path: coreNormPath(dir) }), `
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

/* ---------------- 音乐库树（左栏两个视图：歌手/专辑、目录） ---------------- */
function renderTree() {
  if (S.sideTab === "dir") return renderDirTree();
  return renderAlbumTree();
}

function renderAlbumTree() {
  const kw = S.treeSearch.trim().toLowerCase();
  const tree = $("#tree");
  const artists = S.lib.artists || [];
  if (!artists.length) {
    tree.innerHTML = `<div class="empty">${tr("还没有曲目数据，点右上角「扫描音乐库」")}</div>`;
    MLD.main.updateSelInfo();
    return;
  }
  // 专辑列表不再带曲目明细，按歌名搜索改用 /api/tracks 的全量曲目：
  // 先算出命中的专辑 id，树里再按 id 匹配，否则「搜歌名」会一条都搜不到。
  const trackHit = new Set();
  if (kw && !S.tracksReady) {
    // 按歌名搜索依赖曲目全量：还没拉到就先显示“正在加载”，
    // 不要先用空表算一遍“没有匹配的歌手/专辑”再跳变。
    if (MLD.library.tracksPending(tree, () => { if (S.treeSearch.trim()) renderTree(); })) {
      MLD.main.updateSelInfo();
      return;
    }
  }
  if (kw) {
    Object.values(S.tracks || {}).forEach(t => {
      const n = ((t.name || "") + " " + (t.title || "")).toLowerCase();
      if (n.includes(kw)) trackHit.add(t.album_id);
    });
  }
  let html = "";
  let shown = 0;
  artists.forEach(a => {
    const all = (a.albums || []).filter(al =>
      !kw || a.name.toLowerCase().includes(kw) ||
      al.name.toLowerCase().includes(kw) ||
      trackHit.has(al.id)
    );
    if (!all.length) return;
    const albums = all.filter(al => !al.single);
    const singles = all.filter(al => al.single);
    shown++;
    const open = S.openArtists.has(a.id) || kw;
    const allIds = all.map(al => al.id);
    const selCount = allIds.filter(id => S.selAlbums.has(id)).length;
    const missCount = all.reduce((n, al) => n + (al.stats.missing || 0), 0);
    const albumRows = albums.map(al => `
          <div class="album-row" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
            <span class="cnt">${al.stats.tracks}</span>
          </div>`).join("");
    const singleRows = singles.map(al => `
          <div class="album-row single" data-album="${al.id}">
            <input type="checkbox" class="al-check" data-album="${al.id}" ${S.selAlbums.has(al.id) ? "checked" : ""}>
            <span class="nm" title="${esc(al.name)}">${esc(al.name)}</span>
          </div>`).join("");
    html += `<div class="artist" data-artist="${a.id}">
      <div class="artist-head${S.artistFilter === a.id ? " active" : ""}">
        <span class="caret ${open ? "open" : ""}">▶</span>
        <input type="checkbox" class="a-check" data-artist="${a.id}"
          ${selCount === allIds.length ? "checked" : ""} ${selCount && selCount < allIds.length ? "data-indet=1" : ""}>
        <span class="artist-name" title="${esc(a.name)}">${esc(a.name)}</span>
        ${missCount ? `<span class="badge miss">${tr("缺{n}", { n: missCount })}</span>` : ""}
        <span class="badge">${all.length}</span>
      </div>
      <div class="albums ${open ? "open" : ""}">
        ${albumRows}
        ${singles.length ? `<div class="single-group">
          <div class="single-head"><span>${tr("单曲")}</span><span class="badge">${singles.length}</span></div>
          ${singleRows}
        </div>` : ""}
      </div>
    </div>`;
  });
  tree.innerHTML = shown ? html : `<div class="empty">${tr("没有匹配的歌手 / 专辑")}</div>`;
  $$(".a-check", tree).forEach(cb => { if (cb.getAttribute("data-indet")) cb.indeterminate = true; });
  MLD.main.updateSelInfo();
  bindTree();
}

/* ---------------- 目录视图：按真实路径逐级展开 ---------------- */
// 从曲目 album_dir 拼出目录树，绕开 album_id 归并（同一 album_id 的不同文件夹会分开）。
// 每个节点携带 dir 路径、直接曲目数、子树曲目数。
/* 目录树缓存：建树要遍历全部曲目，折叠/展开一次也整树重算的话，万级库会明显卡。
   只有曲目版本（每次重拉 /api/tracks +1）或音乐根配置变化才重建。 */
let _dirTreeCache = null;

function buildDirTree() {
  // 配置里 music_dirs 可能是数组、单个字符串或缺失，统一成数组，避免 .filter 报错导致整棵树不渲染。
  const rawRoots = (S.config && S.config.music_dirs) || [];
  const rootList = Array.isArray(rawRoots) ? rawRoots : [rawRoots];
  const roots = rootList.filter(Boolean).map(d => String(d).replace(/[\\/]+$/, ""));
  const cacheKey = (S.tracksVersion || 0) + "|" + roots.map(r => coreNormPath(r)).join(" ; ");
  if (_dirTreeCache && _dirTreeCache.key === cacheKey) return _dirTreeCache.root;
  const root = { name: tr("音乐库"), path: "", children: {}, direct: [], count: 0, isRoot: true };
  const norm = p => coreNormPath(p);
  // 节点按 dirKey 归并；path 保留原样（显示文件夹名要用真实大小写）。
  const nodes = new Map();
  const ensure = (path) => {
    const k = dirKey(path);
    if (nodes.has(k)) return nodes.get(k);
    const node = { name: path.split(/[\\/]/).filter(Boolean).pop() || path, path, children: {}, direct: [], count: 0, isRoot: false };
    nodes.set(k, node);
    return node;
  };
  Object.values(S.tracks || {}).forEach(t => {
    // 目录字段兜底：优先 album_dir，缺失时用文件路径的父目录，避免老曲库没这个字段就整棵树为空。
    let rawDir = t.album_dir || "";
    if (!rawDir && t.path) rawDir = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = norm(rawDir);
    if (!ad) return;
    // 把 album_dir 挂到对应的音乐根下：优先匹配最长的根，避免 /music 抢掉 /music2
    let base = "";
    let best = "";
    const adKey = dirKey(ad);
    roots.forEach(r => {
      const nr = norm(r);
      const nrKey = dirKey(r);
      if ((adKey === nrKey || adKey.startsWith(nrKey + "/")) && nr.length > best.length) best = nr;
    });
    let parts, makePath;
    if (best) {
      base = best;
      // 用 key 的长度切原始字符串（两者长度一致），保留真实的目录大小写用于显示。
      const rel = ad.slice(dirKey(best).length).replace(/^[/\\]+/, "");
      parts = rel.split("/").filter(Boolean);
      makePath = (i) => base + "/" + parts.slice(0, i + 1).join("/");
    } else {
      // 未落在任何已配置音乐根下的曲目：沿真实 album_dir 的前缀建节点，不再凭空加 "/"。
      // Windows 盘符（D:/Music/X）或相对路径（Rock/X）加了前缀就和 album_dir 对不上，
      // 点进去会是 0 首，勾选也命中不了。
      parts = ad.split("/").filter(Boolean);
      makePath = (i) => parts.slice(0, i + 1).join("/");
    }
    let cur = base ? ensure(base) : root;
    parts.forEach((part, i) => {
      cur = ensure(makePath(i));
      cur.name = part;
    });
    cur.direct.push(t);
  });
  // 重新按 path 建立父子关系
  const all = [root, ...nodes.values()];
  all.forEach(n => { n.children = {}; n.count = n.direct.length; });
  all.forEach(n => {
    if (n === root) return;
    const parentPath = n.path.includes("/") ? n.path.slice(0, n.path.lastIndexOf("/")) : "";
    const parent = parentPath && nodes.has(dirKey(parentPath)) ? nodes.get(dirKey(parentPath)) : root;
    parent.children[n.path] = n;
  });
  // 自底向上统计子树曲目数
  const countRec = (n) => {
    n.count = n.direct.length;
    Object.values(n.children).forEach(ch => { n.count += countRec(ch); });
    return n.count;
  };
  countRec(root);
  _dirTreeCache = { key: cacheKey, root };
  return root;
}

function coreNormPath(p) {
  return String(p || "").replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/+$/, "");
}

/* 目录比较用的键。
   节点 path 保留原始大小写（要显示文件夹名），但比较必须用同一口径：
   NAS / Linux 的文件系统区分大小写，默认按真实字符串精确比较；
   Windows 文件系统本身不区分大小写，才统一转小写，否则同一目录的
   大小写差异会让右侧曲目列表变成 0 首。 */
const DIR_CASE_INSENSITIVE = (() => {
  const p = String((typeof navigator !== "undefined" && navigator.platform) || "");
  const ua = String((typeof navigator !== "undefined" && navigator.userAgent) || "");
  return /Win/i.test(p) || /Windows/i.test(ua);
})();

function dirKey(p) {
  const s = coreNormPath(p);
  return DIR_CASE_INSENSITIVE ? s.toLowerCase() : s;
}

function renderDirTree() {
  const tree = $("#tree");
  // 整棵目录树都由曲目的真实路径拼出来，曲目全量还没按需加载时先拉一次，
  // 不要显示成“还没有目录数据”（那会让用户以为库是空的）。
  if (MLD.library.tracksPending(tree, () => { renderTree(); MLD.main.renderMain(); })) {
    MLD.main.updateSelInfo();
    return;
  }
  const kw = S.treeSearch.trim().toLowerCase();
  const root = buildDirTree();
  const allNodes = [root];
  const walk = (n) => { Object.values(n.children).forEach(c => { allNodes.push(c); walk(c); }); };
  walk(root);
  // 重建后选中的目录可能已经不存在（被删/改名）：清掉过滤，否则右侧一直显示
  // “这个目录下没有曲目”，左侧树却已经没有对应节点，只能手动点「返回目录树」。
  if (S.dirFilter && !allNodes.some(n => n.path === S.dirFilter)) S.dirFilter = "";
  // 目录树默认全展开；S.dirCollapsed 只记录「用户手动折叠」的节点。
  // 这样扫描后新出现的节点天然展开，不再需要 dirsInit 一次性标记（那个标记
  // 在曲库加载前就消费掉，导致扫描后全折叠、只能靠搜索才展开）。
  if (allNodes.length <= 1) {
    const total = Object.keys(S.tracks || {}).length;
    const withDir = Object.values(S.tracks || {}).filter(t => t.album_dir || t.path).length;
    tree.innerHTML = `<div class="empty">${tr("还没有目录数据")}<br><span style="font-size:11px">${tr("曲库 {total} 首，其中有路径信息 {withDir} 首", { total, withDir })}</span></div>`;
    MLD.main.updateSelInfo();
    return;
  }
  // 搜索命中一次后序遍历算好：节点自己命中（名字/路径/直属曲目歌名·演唱者）
  // 或子树里有命中都标在 _kwHit 上。以前每个节点都递归重扫子树，
  // 搜索状态下是 O(节点数 × 曲目数)，万级库一输入就卡。
  const markHit = (n) => {
    let hit = !!kw && (
      n.name.toLowerCase().includes(kw)
      || n.path.toLowerCase().includes(kw)
      || (n.direct || []).some(t =>
        (t.name || "").toLowerCase().includes(kw)
        || (t.title || "").toLowerCase().includes(kw)
        || (t.artist || "").toLowerCase().includes(kw))
    );
    Object.values(n.children).forEach(ch => { if (markHit(ch)) hit = true; });
    // 子孙命中时父辈也要显示，否则搜索专辑名会被中间层挡掉。
    n._kwHit = hit;
    return hit;
  };
  markHit(root);
  const subtreeMatch = (n) => !kw || n._kwHit;
  const renderNode = (n, depth) => {
    if (!subtreeMatch(n) && !n.isRoot) return "";
    const children = Object.values(n.children);
    // 默认展开；只有用户手动折叠过的节点才收起。搜索时强制全部展开。
    const open = !S.dirCollapsed.has(n.path) || !!kw;
    const selected = !n.isRoot && S.dirFilter === n.path;
    const pad = n.isRoot ? 0 : depth;
    let html = `<div class="dir-node${selected ? " sel" : ""}" data-dir="${esc(n.path)}" style="padding-left:${8 + pad * 15}px">`
      + (children.length ? `<span class="caret dir-caret ${open ? "open" : ""}" data-dir-toggle="${esc(n.path)}">▶</span>` : '<span class="caret-dir-space"></span>')
      + `<span class="dir-name" title="${esc(n.path)}">${esc(n.isRoot ? tr("音乐库") : n.name)}</span>`
      + (n.isRoot ? "" : `<span class="badge">${n.count}</span>`)
      + `</div>`;
    if (open && children.length) {
      children.forEach(ch => { html += renderNode(ch, depth + 1); });
    }
    return html;
  };
  let html = "";
  Object.values(root.children).forEach(ch => { html += renderNode(ch, 0); });
  // children 是「路径→节点」的对象 map，没有 .length；此前误用 .length 恒为 undefined，
  // 导致 !root.children.length 恒为 true——不搜索(kw 为空)时整棵树被替换成空提示，
  // 一搜索(kw 非空)才显示。这就是「扫描后目录不显示、搜一下才出来」的根本原因。
  if (!Object.keys(root.children).length && !kw) html = `<div class="empty">${tr("还没有目录数据")}<br><span style="font-size:11px">${tr("曲库 {n} 首", { n: Object.keys(S.tracks || {}).length })}</span></div>`;
  tree.innerHTML = html || `<div class="empty">${tr("没有匹配的目录")}</div>`;
  bindDirTree();
  MLD.main.updateSelInfo();
}

function bindDirTree() {
  const tree = $("#tree");
  $$(".dir-caret", tree).forEach(c => {
    c.addEventListener("click", e => {
      e.stopPropagation();
      const p = c.getAttribute("data-dir-toggle");
      // 语义反转：dirCollapsed 存「折叠」的节点，点一下切换折叠状态。
      if (S.dirCollapsed.has(p)) S.dirCollapsed.delete(p); else S.dirCollapsed.add(p);
      renderDirTree();
    });
  });
  $$(".dir-node", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.closest(".dir-caret")) return;
      const p = row.getAttribute("data-dir");
      S.dirFilter = p;
      S.dirCollapsed.delete(p);   // 点开目录时确保它是展开的
      S.view = "dirtracks";
      // 切目录会清空勾选（不同目录的曲目混在一起批量写标签会写错文件夹），
      // 但必须明确告诉用户，否则从别的目录切回来发现勾选全没了，像是界面丢状态。
      if (S.selTracks.size) toast(tr("已清空 {n} 首之前的勾选", { n: S.selTracks.size }), "ok");
      S.selTracks.clear();
      MLD.main.renderMain();
      renderTree();
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  });
}

// 目录视图：选中目录（含子目录）下的所有曲目，按真实路径取，不走 album_id 分组
function tracksInDir(dir) {
  // 与 buildDirTree 用同一个 dirKey：以前这里另外 toLowerCase()，
  // NAS 上同时存在 Music/ABBA 与 Music/abba 时，点哪个都会把两个目录的曲目
  // 一起列出来，接着「全选 → 快速修改标签/统一封面」就会写进另一个文件夹。
  const normDir = dirKey(dir);
  return Object.values(S.tracks || {}).filter(t => {
    // 与 buildDirTree 同一套兜底：album_dir 为空的老曲目用 path 父目录，
    // 否则左栏树里可见（还带计数）、点进右侧却 0 首，勾选也无法命中。
    let raw = t.album_dir || "";
    if (!raw && t.path) raw = t.path.replace(/[\\/][^\\/]*$/, "");
    const ad = dirKey(raw);
    return ad === normDir || ad.startsWith(normDir + "/");
  });
}

function bindTree() {
  const tree = $("#tree");
  $$(".artist-head", tree).forEach(head => {
    head.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      const id = head.parentElement.getAttribute("data-artist");
      if (e.target.classList.contains("caret")) {
        if (S.openArtists.has(id)) S.openArtists.delete(id); else S.openArtists.add(id);
        renderTree();
        return;
      }
      // 左树负责定位：点艺术家名 = 主视图列出该艺术家全部专辑；再点一次取消范围。
      S.artistFilter = S.artistFilter === id ? "" : id;
      if (S.artistFilter) S.lastScopeArtist = id;
      if (!S.artistFilter) S.lastScopeArtist = "";
      S.openArtists.add(id);
      S.view = "albums";
      S.currentAlbum = null;
      S.filter = "all";
      S.statKind = null;
      S.search = "";
      const gs = $("#gridSearch");
      if (gs) gs.value = "";
      S.selAlbums.clear();
      S.gridPage = 1;
      MLD.main.renderMenu();
      MLD.main.renderMain();
      renderTree();
    });
  });
  $$(".a-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const artist = S.lib.artists.find(a => a.id === cb.getAttribute("data-artist"));
      if (!artist) return;
      (artist.albums || []).forEach(al => {
        if (cb.checked) S.selAlbums.add(al.id); else S.selAlbums.delete(al.id);
      });
      renderTree(); MLD.main.renderMain();
    });
  });
  $$(".al-check", tree).forEach(cb => {
    cb.addEventListener("change", e => {
      e.stopPropagation();
      const id = cb.getAttribute("data-album");
      if (cb.checked) S.selAlbums.add(id); else S.selAlbums.delete(id);
      renderTree(); MLD.main.renderMain();
    });
  });
  $$(".album-row", tree).forEach(row => {
    row.addEventListener("click", e => {
      if (e.target.matches("input")) return;
      MLD.detail.openAlbum(row.getAttribute("data-album"));
    });
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.tree。 */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, {
  albumOfTrack, selectedTracksInDir, openDirTagsEditor, renderTree,
  renderAlbumTree, renderDirTree, bindTree, bindDirTree, coreNormPath, tracksInDir,
});
})(window.MLD = window.MLD || {});
