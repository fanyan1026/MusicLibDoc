/* 原生 ES module 构建产物（源：web-src/03b-dir-tree-render.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./02b3-library-tracks-load.esm.js";
import "./03b-dir-tree-build.esm.js";
import "./03c-dir-tree-bind.esm.js";
import "./04a-selection.esm.js";

/*
 * @import cmd: on
 * @export tree: renderDirTree
 * @import core: esc
 * @import dom: $
 * @import i18n: tr
 * @import library: tracksPending
 * @import main: updateSelInfo

 * @import tree: bindDirTree, buildDirTree
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, esc } from "./01-core.esm.js";
import { tracksPending } from "./02b3-library-tracks-load.esm.js";
import { buildDirTree } from "./03b-dir-tree-build.esm.js";
import { bindDirTree } from "./03c-dir-tree-bind.esm.js";
import { updateSelInfo } from "./04a-selection.esm.js";

const S = MLD.state;

/* 目录树渲染：搜索命中标记、展开/折叠、选中态与空库提示。
   节点树由 03b-dir-tree-build 构建，本段加载在其后。 */
export function renderDirTree() {
  const tree = $("#tree");
  // 整棵目录树都由曲目的真实路径拼出来，曲目全量还没按需加载时先拉一次，
  // 不要显示成“还没有目录数据”（那会让用户以为库是空的）。
  if (tracksPending(tree, () => { MLD.cmd.run("tree.renderTree"); MLD.cmd.run("main.render"); })) {
    updateSelInfo();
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
    updateSelInfo();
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
  updateSelInfo();
}

MLD.cmd.on("tree.renderDirTree", renderDirTree);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { renderDirTree });
