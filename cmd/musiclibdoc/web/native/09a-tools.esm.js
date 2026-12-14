/* 原生 ES module 构建产物（源：web-src/09a-tools.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09d0-regions-rules.esm.js";

/*
 * @import cmd: run
 * @export tools: BUILTIN_CATS, BUILTIN_CAT_CODES, MULTI_LANG_CODES, fillOrgForm
 * @import dom: $, $$
 * @import regions: categoryLines
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { $, $$ } from "./01-core.esm.js";
import { categoryLines } from "./09d0-regions-rules.esm.js";

/* 内置四类与它们默认认的国家码：欧美 / 其它 不填也能用，用户要改就覆盖。

   这里的类别名是**数据**，不是界面文案：它们是 config.json 里 categories 的键，
   整理时还会被直接当成磁盘目录名（曲库里就会出现「华语」「日韩」这些文件夹）。
   所以它们不能走 tr()——英文界面下新建的库会变成英文目录，和已有库对不上。
   `// i18n-data` 区块就是给文禁用的白名单，区块必须成对收尾（门禁会校验）。 */
// i18n-data:start 内置类别名：config 键 + 磁盘目录名，不翻译
export const BUILTIN_CAT_CODES = {
  "华语": ["CN", "HK", "TW", "MO"],
  // SG / MY / ID / TH / PH / VN 等不是按国家定类，而是看歌手是不是中文名，
  // 所以不写进内置码表：写在表里会把当地英文歌手也硬塞成华语。

  "日韩": ["JP", "KR", "KP"],
  "欧美": ["US", "GB", "CA", "AU", "NZ", "IE", "FR", "DE", "IT", "ES", "PT", "NL",
    "BE", "CH", "AT", "SE", "NO", "DK", "FI", "PL", "RU", "GR", "CZ",
    "TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
    "BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA", "GT", "SV", "HN", "NI", "TT"],
  "其它": [],
};
export const BUILTIN_CATS = ["华语", "日韩", "欧美", "其它"];
// i18n-data:end
// 这些地区本地也出中文歌手：不按国家定类，按歌手名是不是中文来判，
// 所以从「华语」那一列里剔掉，免得把当地的英文歌手也塞成华语。
export const MULTI_LANG_CODES = ["SG", "MY", "ID", "TH", "PH", "VN", "MM", "KH", "LA", "BN"];

/* 整理表单回填：把配置里的目录/模板/分类/地区写回设置页。
   类别表的读写与 payload 在 09a0 里，加载晚于本段，统一走 MLD.tools 运行时取。 */
export function fillOrgForm(c) {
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
  if ($("#cfgOrgCategories")) $("#cfgOrgCategories").value = categoryLines(og.categories || []);
  const rg = og.regions || {};
  // 两个开关：地区分类层总开关；性别/组合细分开关（关掉等于老的 mode=off）。
  if ($("#cfgOrgRegionOn")) $("#cfgOrgRegionOn").checked = rg.enabled !== false;
  $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = rg.enabled === false; });
  if ($("#cfgOrgRegionDefault")) $("#cfgOrgRegionDefault").value = rg.default || "";
  // 地区类别表：类别 / 库里文件夹名 / 国家码，三处配置合成一张表。
  MLD.shared.catDirRows = MLD.cmd.run("tools.catDirRowsFromConfig", og);
  MLD.cmd.run("tools.renderCatDirRows");
  MLD.cmd.run("settings.loadCatDirCandidates");
  const spl = rg.split || {};
  // 老配置只有 enabled：false 视作 off，其余一律按 auto（不强制细分）。
  const splitMode = spl.mode || (spl.enabled === false ? "off" : "auto");
  if ($("#cfgOrgSplitOn")) $("#cfgOrgSplitOn").checked = splitMode !== "off";
  // 下拉只留 auto / on；off 由上面的开关表达，老配置的 off 也要能显示。
  if ($("#cfgOrgSplitMode")) $("#cfgOrgSplitMode").value = splitMode === "on" ? "on" : "auto";
  const splOff = splitMode === "off";
  $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
    .forEach(el => { el.disabled = splOff; });
  // 性别/组合分类的默认落位名同样是**数据**：留空时按这三个名字建目录，
  // 一旦走 tr() 就会在英文界面下建出英文文件夹，和库里已有的对不上。
  // i18n-data:start 默认目录名（写进 config 与磁盘），不翻译
  if ($("#cfgOrgSplitMale")) $("#cfgOrgSplitMale").value = spl.male || "男歌手";
  if ($("#cfgOrgSplitFemale")) $("#cfgOrgSplitFemale").value = spl.female || "女歌手";
  if ($("#cfgOrgSplitGroup")) $("#cfgOrgSplitGroup").value = spl.group || "组合";
  // i18n-data:end
}

/* 整理表单回填入口；类别表配置的读写见 09a0-tools-categories。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { BUILTIN_CATS, BUILTIN_CAT_CODES, MULTI_LANG_CODES, fillOrgForm });
