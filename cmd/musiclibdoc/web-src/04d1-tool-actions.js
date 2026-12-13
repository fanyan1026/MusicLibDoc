(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { tr } = MLD.i18n;
/* 工具动作栏与当前列表全选 */
function renderToolActions() {
  const box = $("#toolActions");
  if (!box) return;
  if (S.viewer) {
    box.innerHTML = `<span class="menu-empty">${tr("只读访客：可以浏览、搜索、试听和查看歌词；整理/修复/写入操作仅管理员可用")}</span>`;
    return;
  }
  const body = box.closest(".menu-body");
  if (body) body.classList.remove("hidden");
  box.classList.remove("hidden");
  const nT = S.selTracks.size, nA = S.selAlbums.size;
  let html = "";
  if (S.sideTab === "dir") {
    // 目录模式固定显示目录专属工具，不随专辑模式的 view 变化。
    const rows = S.dirFilter ? MLD.tree.tracksInDir(S.dirFilter).length : 0;
    // 快速修改标签只认右侧勾选的曲目，不再默认整夹全选。
    const chosen = S.dirFilter ? MLD.tree.selectedTracksInDir(S.dirFilter).length : 0;
    html = MLD.main.menuBtn("dir_edittags", tr("快速修改标签{state}", { state: chosen ? tr("（选中 {n} 首）", { n: chosen }) : tr("（先勾选曲目）") }), { primary: true, disabled: !chosen, title: tr("只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组") })
      + MLD.main.menuBtn("sel_all", tr("全选（{n} 首）", { n: rows }), { disabled: !rows })
      + MLD.main.menuBtn("sel_none", tr("取消全选"), { disabled: !rows || !nT });
    box.innerHTML = html;
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    const kind = S.statKind;
    const rows = MLD.library.statRows(kind).length;
    const noneT = nT === 0;
    const tabName = { missing: tr("缺歌词"), bad: tr("严重"), warn: tr("警告"), ok: tr("正常"), info: tr("提醒") }[kind] || tr("曲目");
    const sufT = nT ? tr("（{n} 首）", { n: nT }) : "";
    if (kind === "missing") {
      html = MLD.main.menuBtn("track_download", tr("下载歌词") + sufT, { primary: true, disabled: noneT, title: tr("按曲目所属专辑分组；未匹配先选平台专辑（元数据），已匹配按整张专辑生成补缺预览") });
    } else if (kind === "bad") {
      html = MLD.main.menuBtn("track_quick_severe", tr("修复所选（仅严重）") + sufT, { primary: true, disabled: noneT, title: tr("本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）") });
    } else if (kind === "warn") {
      html = MLD.main.menuBtn("track_quick_warn", tr("修复所选（仅警告）") + sufT, { primary: true, disabled: noneT, title: tr("只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类") })
        + MLD.main.menuBtn("track_mark", tr("跳过并锁定") + sufT, { disabled: noneT, title: tr("歌词保持不变，之后不再反复处理这些曲目") });
    } else if (kind === "ok" || kind === "info") {
      html = MLD.main.menuBtn("track_verify", tr("核对所选") + sufT, { primary: true, disabled: noneT, title: tr("只读核对：把本地歌词和平台歌词比一遍，不改文件") });
    }
    html += MLD.main.menuBtn("track_tag", tr("刮削标签") + sufT, { disabled: noneT, title: tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词") })
      + MLD.main.menuBtn("sel_all", tr("全选{tab}{n}", { tab: tabName, n: rows ? tr("（{n} 首）", { n: rows }) : "" }), { disabled: !rows })
      + MLD.main.menuBtn("sel_none", tr("取消全选"), { disabled: !rows || noneT });
    box.innerHTML = html || `<span class="menu-empty">${tr("当前类目没有可用动作")}</span>`;
    return;
  }

  if (S.view === "detail") {
    box.innerHTML = "";
    box.classList.add("hidden");
    if (body) body.classList.add("hidden");
    return;
  }

  const rowCount = MLD.detail.viewAlbums().length;
  const noneA = nA === 0;
  const sub = S.filter || "all";
  const sufA = nA ? tr("（{n} 张）", { n: nA }) : "";
  const sufRow = rowCount ? tr("（{n} 张）", { n: rowCount }) : "";
  if (sub === "none") {
    html = MLD.main.menuBtn("album_match", tr("匹配所选") + sufA, { primary: true, disabled: noneA, title: tr("只建立平台专辑映射，不下载歌词；失败保持未匹配") })
      + MLD.main.menuBtn("album_download", tr("下载歌词") + sufA, { disabled: noneA, title: tr("直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴") })
      + MLD.main.menuBtn("sel_all", tr("全选未匹配") + sufRow, { disabled: !rowCount })
      + MLD.main.menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else if (sub === "matched") {
    html = MLD.main.menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留") })
      + MLD.main.menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + MLD.main.menuBtn("sel_all", tr("全选已匹配") + sufRow, { disabled: !rowCount })
      + MLD.main.menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else {
    html = MLD.main.menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴") })
      + MLD.main.menuBtn("album_plan", tr("整理所选") + sufA, { disabled: noneA, title: tr("直接启动完整自动整理，不再逐张弹计划窗") })
      + MLD.main.menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + MLD.main.menuBtn("sel_all", tr("全选专辑") + sufRow, { disabled: !rowCount })
      + MLD.main.menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  }
  html += MLD.main.menuBtn("album_tag", tr("刮削标签") + sufA, { disabled: noneA, title: tr("用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词") });
  box.innerHTML = html;
}

/* 全选/取消全选只作用于当前列表，不再动全库 */
function selectCurrentList(on) {
  if (S.sideTab === "dir") {
    if (!S.dirFilter) return;
    const ids = MLD.tree.tracksInDir(S.dirFilter).map(t => t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else if (S.view === "tracks" && S.statKind) {
    const ids = MLD.library.statRows(S.statKind).map(r => r.t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else {
    const ids = MLD.detail.viewAlbums().map(al => al.id);
    ids.forEach(id => on ? S.selAlbums.add(id) : S.selAlbums.delete(id));
  }
  MLD.tree.renderTree();
  MLD.main.renderMain();
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderToolActions, selectCurrentList });
})(window.MLD = window.MLD || {});
