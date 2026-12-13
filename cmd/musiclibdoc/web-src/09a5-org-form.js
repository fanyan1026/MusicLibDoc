(function (MLD) {
const { $, $$ } = MLD.dom;

/* 整理表单回填：与预览/执行共用同一套分类层字段。 */
function fillOrgForm(c) {
  const og = (c && c.organize) || {};
  if ($("#cfgOrgInbox")) $("#cfgOrgInbox").value = og.inbox || "";
  if ($("#cfgOrgRoot")) $("#cfgOrgRoot").value = og.root || "";
  if ($("#cfgOrgTemplate")) $("#cfgOrgTemplate").value = og.template || "";
  if ($("#cfgOrgOverwrite")) $("#cfgOrgOverwrite").value = og.overwrite || "quality";
  if ($("#cfgOrgDeleteSource")) $("#cfgOrgDeleteSource").checked = og.delete_source !== false;
  if ($("#cfgOrgReuseAlbum")) $("#cfgOrgReuseAlbum").checked = og.reuse_album_dir !== false;
  if ($("#cfgOrgAutoIngest")) $("#cfgOrgAutoIngest").checked = !!og.auto_ingest;
  if ($("#cfgOrgVerifyIntegrity")) $("#cfgOrgVerifyIntegrity").checked = og.verify_integrity !== false;
  if ($("#cfgOrgFfmpegPath")) $("#cfgOrgFfmpegPath").value = og.ffmpeg_path || "";
  if ($("#cfgOrgAutoDelay")) {
    const n = Number(og.auto_ingest_delay);
    $("#cfgOrgAutoDelay").value = String(Number.isFinite(n) && n >= 30 ? n : 120);
  }
  // 分类与地区：回填成可读的文本行。用户在库里已经分好的目录不在这里，
  // 这里只展示规则与缓存——两者都只是「新艺人」的落位依据。
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = MLD.regions.categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  MLD.shared.catDirRows = MLD.tools.catDirRowsFromConfig(og);
  MLD.tools.renderCatDirRows();
  MLD.settings.loadCatDirCandidates();
  const spl = rg.split || {};
  // 老配置只有 enabled：false 视作 off，其余一律按 auto（不强制细分）。
  const splitMode = spl.mode || (spl.enabled === false ? "off" : "auto");
  if ($("#cfgOrgSplitOn")) $("#cfgOrgSplitOn").checked = splitMode !== "off";
  // 下拉只留 auto / on；off 由上面的开关表达，老配置的 off 也要能显示。
  if ($("#cfgOrgSplitMode")) $("#cfgOrgSplitMode").value = splitMode === "on" ? "on" : "auto";
  const splOff = splitMode === "off";
  $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
    .forEach(el => { el.disabled = splOff; });
  if ($("#cfgOrgSplitMale")) $("#cfgOrgSplitMale").value = spl.male || "男歌手";
  if ($("#cfgOrgSplitFemale")) $("#cfgOrgSplitFemale").value = spl.female || "女歌手";
  if ($("#cfgOrgSplitGroup")) $("#cfgOrgSplitGroup").value = spl.group || "组合";
}

Object.assign(MLD.tools, { fillOrgForm });
})(window.MLD = window.MLD || {});
