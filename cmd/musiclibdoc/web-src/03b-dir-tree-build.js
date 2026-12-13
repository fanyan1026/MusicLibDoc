(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc } = MLD.core;
const { tr } = MLD.i18n;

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
  if (MLD.library.tracksPending(tree, () => { MLD.tree.renderTree(); MLD.main.renderMain(); })) {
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
  MLD.tree.bindDirTree();
  MLD.main.updateSelInfo();
}

/* 目录树构建与渲染。 */
Object.assign(MLD.tree, { renderDirTree, coreNormPath, dirKey });
})(window.MLD = window.MLD || {});
