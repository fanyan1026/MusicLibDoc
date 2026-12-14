/* 原生 ES module 构建产物（源：web-src/03b-dir-tree-build.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./03b-dir-tree-norm.esm.js";

/*
 * @export tree: buildDirTree
 * @import i18n: tr
 * @import tree: coreNormPath, dirKey
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const { tr } = MLD.i18n;const S = MLD.state;

let _dirTreeCache = null;

/* 目录树的纯构建：从曲目 album_dir 拼出节点树，不做渲染。
   路径归一与大小写口径在 03b-dir-tree-norm 里，加载晚于本段，统一走 MLD.tree 运行时取。 */
export function buildDirTree() {
  // 配置里 music_dirs 可能是数组、单个字符串或缺失，统一成数组，避免 .filter 报错导致整棵树不渲染。
  const rawRoots = (S.config && S.config.music_dirs) || [];
  const rootList = Array.isArray(rawRoots) ? rawRoots : [rawRoots];
  const roots = rootList.filter(Boolean).map(d => String(d).replace(/[\\/]+$/, ""));
  const cacheKey = (S.tracksVersion || 0) + "|" + roots.map(r => MLD.tree.coreNormPath(r)).join(" ; ");
  if (_dirTreeCache && _dirTreeCache.key === cacheKey) return _dirTreeCache.root;
  const root = { name: tr("音乐库"), path: "", children: {}, direct: [], count: 0, isRoot: true };
  const norm = p => MLD.tree.coreNormPath(p);
  // 节点按 dirKey 归并；path 保留原样（显示文件夹名要用真实大小写）。
  const nodes = new Map();
  const ensure = (path) => {
    const k = MLD.tree.dirKey(path);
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
    const adKey = MLD.tree.dirKey(ad);
    roots.forEach(r => {
      const nr = norm(r);
      const nrKey = MLD.tree.dirKey(r);
      if ((adKey === nrKey || adKey.startsWith(nrKey + "/")) && nr.length > best.length) best = nr;
    });
    let parts, makePath;
    if (best) {
      base = best;
      // 用 key 的长度切原始字符串（两者长度一致），保留真实的目录大小写用于显示。
      const rel = ad.slice(MLD.tree.dirKey(best).length).replace(/^[/\\]+/, "");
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
    const parent = parentPath && nodes.has(MLD.tree.dirKey(parentPath)) ? nodes.get(MLD.tree.dirKey(parentPath)) : root;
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

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { buildDirTree });
