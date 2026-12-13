/* 工具动作与专辑徽标：当前列表全选、工具动作栏、问题标签、状态徽标 */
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
    const rows = S.dirFilter ? tracksInDir(S.dirFilter).length : 0;
    // 快速修改标签只认右侧勾选的曲目，不再默认整夹全选。
    const chosen = S.dirFilter ? selectedTracksInDir(S.dirFilter).length : 0;
    html = menuBtn("dir_edittags", tr("快速修改标签{state}", { state: chosen ? tr("（选中 {n} 首）", { n: chosen }) : tr("（先勾选曲目）") }), { primary: true, disabled: !chosen, title: tr("只对右侧勾选的曲目写专辑名 / 专辑艺人 / 演唱者标签，可选统一替换专辑封面；不走专辑匹配分组") })
      + menuBtn("sel_all", tr("全选（{n} 首）", { n: rows }), { disabled: !rows })
      + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || !nT });
    box.innerHTML = html;
    return;
  }
  if (S.view === "tracks" && S.statKind) {
    const kind = S.statKind;
    const rows = statRows(kind).length;
    const noneT = nT === 0;
    const tabName = { missing: tr("缺歌词"), bad: tr("严重"), warn: tr("警告"), ok: tr("正常"), info: tr("提醒") }[kind] || tr("曲目");
    const sufT = nT ? tr("（{n} 首）", { n: nT }) : "";
    if (kind === "missing") {
      html = menuBtn("track_download", tr("下载歌词") + sufT, { primary: true, disabled: noneT, title: tr("按曲目所属专辑分组；未匹配先选平台专辑（元数据），已匹配按整张专辑生成补缺预览") });
    } else if (kind === "bad") {
      html = menuBtn("track_quick_severe", tr("修复所选（仅严重）") + sufT, { primary: true, disabled: noneT, title: tr("本地可修的严重问题（编码乱码等）就地修；缺歌词/无时间轴自动联网补歌词（自动匹配专辑，不弹确认）") });
    } else if (kind === "warn") {
      html = menuBtn("track_quick_warn", tr("修复所选（仅警告）") + sufT, { primary: true, disabled: noneT, title: tr("只修复警告类问题（双语未整理、抬头缺失、标签不符等），不碰严重类") })
        + menuBtn("track_mark", tr("跳过并锁定") + sufT, { disabled: noneT, title: tr("歌词保持不变，之后不再反复处理这些曲目") });
    } else if (kind === "ok" || kind === "info") {
      html = menuBtn("track_verify", tr("核对所选") + sufT, { primary: true, disabled: noneT, title: tr("只读核对：把本地歌词和平台歌词比一遍，不改文件") });
    }
    html += menuBtn("track_tag", tr("刮削标签") + sufT, { disabled: noneT, title: tr("用平台专辑元数据写专辑/演唱者，并嵌入封面；不改歌词") })
      + menuBtn("sel_all", tr("全选{tab}{n}", { tab: tabName, n: rows ? tr("（{n} 首）", { n: rows }) : "" }), { disabled: !rows })
      + menuBtn("sel_none", tr("取消全选"), { disabled: !rows || noneT });
    box.innerHTML = html || `<span class="menu-empty">${tr("当前类目没有可用动作")}</span>`;
    return;
  }

  if (S.view === "detail") {
    box.innerHTML = "";
    box.classList.add("hidden");
    if (body) body.classList.add("hidden");
    return;
  }

  const rowCount = viewAlbums().length;
  const noneA = nA === 0;
  const sub = S.filter || "all";
  const sufA = nA ? tr("（{n} 张）", { n: nA }) : "";
  const sufRow = rowCount ? tr("（{n} 张）", { n: rowCount }) : "";
  if (sub === "none") {
    html = menuBtn("album_match", tr("匹配所选") + sufA, { primary: true, disabled: noneA, title: tr("只建立平台专辑映射，不下载歌词；失败保持未匹配") })
      + menuBtn("album_download", tr("下载歌词") + sufA, { disabled: noneA, title: tr("直接启动后台任务：先匹配平台专辑（元数据），再按整张专辑补歌词/补时间轴") })
      + menuBtn("sel_all", tr("全选未匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else if (sub === "matched") {
    html = menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：按整张专辑补缺/补时间轴；已有且差异不大的歌词保留") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选已匹配") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  } else {
    html = menuBtn("album_download", tr("下载歌词") + sufA, { primary: true, disabled: noneA, title: tr("直接启动后台任务：未匹配先匹配平台专辑（元数据），已匹配按整张专辑补缺/补时间轴") })
      + menuBtn("album_plan", tr("整理所选") + sufA, { disabled: noneA, title: tr("直接启动完整自动整理，不再逐张弹计划窗") })
      + menuBtn("album_verify", tr("核对歌词") + sufA, { disabled: noneA, title: tr("只读核对，不改歌词") })
      + menuBtn("sel_all", tr("全选专辑") + sufRow, { disabled: !rowCount })
      + menuBtn("sel_none", tr("取消全选"), { disabled: noneA });
  }
  html += menuBtn("album_tag", tr("刮削标签") + sufA, { disabled: noneA, title: tr("用平台专辑元数据写专辑/演唱者标签并嵌入封面；不改歌词") });
  box.innerHTML = html;
}

/* 全选/取消全选只作用于当前列表，不再动全库 */
function selectCurrentList(on) {
  if (S.sideTab === "dir") {
    if (!S.dirFilter) return;
    const ids = tracksInDir(S.dirFilter).map(t => t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else if (S.view === "tracks" && S.statKind) {
    const ids = statRows(S.statKind).map(r => r.t.id);
    ids.forEach(id => on ? S.selTracks.add(id) : S.selTracks.delete(id));
  } else {
    const ids = viewAlbums().map(al => al.id);
    ids.forEach(id => on ? S.selAlbums.add(id) : S.selAlbums.delete(id));
  }
  renderTree();
  renderMain();
}


function albumIssueTags(al) {
  const st = al.stats || {};
  const tags = [];
  if (st.instrumental) tags.push(`<span class="tag">${tr("纯音乐 {n}", { n: st.instrumental })}</span>`);
  if (st.missing) tags.push(`<span class="tag">${tr("缺歌词 {n}", { n: st.missing })}</span>`);
  if (st.encoding) tags.push(`<span class="tag">${tr("乱码 {n}", { n: st.encoding })}</span>`);
  if (st.no_timeline) tags.push(`<span class="tag">${tr("无轴 {n}", { n: st.no_timeline })}</span>`);
  if (st.timeline) tags.push(`<span class="tag warn">${tr("轴异常 {n}", { n: st.timeline })}</span>`);
  if (st.tag) tags.push(`<span class="tag warn">${tr("标签 {n}", { n: st.tag })}</span>`);
  if (st.verified) tags.push(`<span class="tag ${st.verify_bad ? "warn" : "ok"}">${tr("已核对 {done}/{total}", { done: st.verified, total: st.tracks })}${st.verify_bad ? tr(" · 疑似 {n}", { n: st.verify_bad }) : ""}</span>`);
  if (!tags.length) tags.push(`<span class="tag ok">${tr("歌词完好")}</span>`);
  return tags.join("");
}

function albumNameLine(al) {
  // 专辑名以平台查到的结果为准；与文件夹名不同时把文件夹名作为线索附注
  const norm = al.name_source && al.dir_name && al.dir_name !== al.name
    ? `<small class="muted" style="display:block;font-size:11px">${tr("文件夹名：{name}", { name: esc(al.dir_name) })}${al.year ? " · " + al.year : ""}</small>`
    : "";
  return norm;
}

function albumStateTags(al) {
  // 专辑匹配状态徽标：自动/版本差异/待确认/未匹配 + 群星
  const out = [];
  const st = al.state || (al.name_source ? "auto" : "");
  if (al.manual) {
    out.push(`<small class="tag ok" title="${tr("手动选定的版本")}">${tr("已选版本")}</small>`);
    // 手动选过平台版本、且平台曲目数与本地确实不同，才提示差异
    if (al.tracks_total && al.stats && al.tracks_total !== al.stats.tracks) {
      out.push(`<small class="tag warn" title="${tr("平台曲目数与本地不同（缺或多）")}">${tr("版本差异 {local}/{platform}", { local: al.stats.tracks, platform: al.tracks_total })}</small>`);
    }
  } else if (st === "auto") {
    if (al.name_source) out.push(`<small class="tag ok" title="${tr("平台自动匹配")}">${esc(al.name_source)}</small>`);
  } else if (st === "auto_version") {
    // 扫描阶段不显示「版本差异」，避免整库一片黄；等用户在「选择版本」里确认后再提示
  } else if (st === "review") {
    const canConfirm = !!al.suggest && !!al.platform_id && !!al.name_source;
    const tip = canConfirm
      ? tr("有候选但还不放心：点「确认匹配」采用建议版本，或点「手动选版本」换一个")
      : tr("有候选但不放心，点「手动选版本」确认");
    out.push(`<small class="tag warn" title="${esc(tip)}">${tr("待确认")}${al.suggest ? tr("：{name}", { name: esc(al.suggest) }) : ""}</small>`);
    // 一键确认只建立平台映射，不下载歌词；原始候选信息不全时仍走手动选版本。
    if (canConfirm) {
      out.push(`<button type="button" class="tag confirm" data-act="confirmalbum" data-album="${esc(al.id)}" title="${tr("采用建议版本「{name}」，只建立映射，不下载歌词", { name: esc(al.suggest) })}">${tr("确认匹配")}</button>`);
    }
  } else {
    // 老数据可能只有平台映射、没有 state；有映射就按已匹配显示，别再打「未匹配」。
    if (al.name_source || al.platform_id) {
      out.push(`<small class="tag ok" title="${tr("已有平台映射")}">${esc(al.name_source || tr("已匹配"))}</small>`);
    } else {
      out.push(`<small class="tag warn" title="${tr("平台没有找到这张专辑，展示文件夹名")}">${tr("未匹配")}</small>`);
    }
  }
  if (al.artist_kind === "various") {
    out.push(`<small class="tag" title="${tr("专辑内艺人各不相同，统一归到「群星」")}">${tr("群星")}</small>`);
  }
  return out.join("");
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.main。 */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { renderToolActions, selectCurrentList, albumIssueTags, albumNameLine, albumStateTags });
