/* 原生 ES module 构建产物（源：web-src/09a0-tools-categories.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a-tools.esm.js";
import "./09d0-regions-rules.esm.js";

/*
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @export tools: catDirRowsFromConfig, catDirSeedRows, escapeAttr, orgCategoryTablePayload, orgRegionsPayload
 * @import cmd: on
 * @import dom: $
 * @import regions: parseCategoryLines
 * @import tools: BUILTIN_CATS, BUILTIN_CAT_CODES, MULTI_LANG_CODES
 */

import { $ } from "./01-core.esm.js";
import { BUILTIN_CAT_CODES, BUILTIN_CATS, MULTI_LANG_CODES } from "./09a-tools.esm.js";
import { parseCategoryLines } from "./09d0-regions-rules.esm.js";

/* ---------------- 地区类别表 ----------------
 * 用户的理解方式：库里那层文件夹叫「中文」，那「中文」这一类就是华语；
 * 而 CN / TW 的歌手算华语。所以把 categories（类别）/ dirs（类别→文件夹名）/
 * map（国家码→类别）三份配置合成一张表，一行就是「类别 | 库里文件夹叫 | 国家码」。
 */

// 没有任何配置时的四行底稿，让打开设置就能照着填。
export function catDirSeedRows() {
  return BUILTIN_CATS.map(cat => ({
    cat: cat,
    dir: "",
    codes: (BUILTIN_CAT_CODES[cat] || []).join(","),
  }));
}

export function catDirRowsFromConfig(og) {
  const rg = (og && og.regions) || {};
  const dirs = rg.dirs || {};
  const map = rg.map || {};
  // 只有用户还没明确保存过这张表时才展示内置码。保存过一次后，表格就是唯一依据：
  // 清空某行的国家码不能被内置码重新填回来，否则用户永远删不掉。
  const mapExplicit = rg.map_explicit === true;
  const order = [];
  const seen = {};
  const push = (c) => {
    c = String(c || "").trim();
    if (!c || seen[c]) return;
    seen[c] = true;
    order.push(c);
  };
  (og.categories || []).forEach(x => push(x && x.dir));
  Object.keys(dirs).sort().forEach(push);
  Object.keys(map).forEach(k => push(map[k]));
  // 内置四类始终在表里：用户不用自己加「欧美」「其它」。
  BUILTIN_CATS.forEach(push);
  const codesOf = {};
  Object.keys(map).forEach(k => {
    const c = String(map[k] || "").trim();
    if (!c) return;
    (codesOf[c] = codesOf[c] || []).push(k.toUpperCase());
  });
  return order.map(cat => {
    const own = (codesOf[cat] || []).sort();
    const builtin = mapExplicit ? [] : (BUILTIN_CAT_CODES[cat] || []);
    // 没保存过这张表时，内置码和已存的码合并展示；保存过以后只认已存的码，
    // 这样清空「欧美」的国家码、或删掉自建类别后，刷新不会又长回来。
    let codes = own.length ? Array.from(new Set(own.concat(builtin))).sort() : builtin;
    // 「华语」是内置第一类，按索引取，避免在新文件里出现裸中文数据字面量。
    if (cat === BUILTIN_CATS[0]) codes = codes.filter(c => !MULTI_LANG_CODES.includes(c));
    return {
      cat: cat,
      dir: String(dirs[cat] || ""),
      codes: codes.join(","),
    };
  });
}

/* 表 → 配置：类别名同时补进分类规则（没有关键词也留着，好让扫描去认库里已有的目录）。 */
export function orgCategoryTablePayload() {
  const dirs = {};
  const map = {};
  const cats = [];
  MLD.shared.catDirRows.forEach((r) => {
    const cat = String(r.cat || "").trim();
    if (!cat) return;
    if (!cats.includes(cat)) cats.push(cat);
    const dir = String(r.dir || "").trim();
    if (dir) dirs[cat] = dir;
    String(r.codes || "").split(/[,，、\s]+/).forEach((c) => {
      c = c.trim().toUpperCase();
      if (c) map[c] = cat;
    });
  });
  const rules = parseCategoryLines($("#cfgOrgCategories") ? $("#cfgOrgCategories").value : "");
  // 表格是类别清单的唯一依据：删掉一行后，分类规则里同名的旧行也要一起丢弃，
  // 否则下次 catDirRowsFromConfig 会从 categories 把这一行重新画回来。
  const tableRules = rules.filter(x => cats.includes(x.dir));
  cats.forEach((cat) => {
    if (!tableRules.some(x => x.dir === cat)) tableRules.push({ dir: cat });
  });
  return { categories: tableRules, dirs: dirs, map: map };
}

/* 整理表单里「分类层」这一段：预览、执行、保存共用，避免预览用一套、入库用另一套。 */
export function orgRegionsPayload() {
  const t = orgCategoryTablePayload();
  return {
    enabled: $("#cfgOrgRegionOn") ? $("#cfgOrgRegionOn").checked : true,
    map: t.map,
    // 这次提交的 map/dirs 是整张表的真实状态：保存后前端不再补内置码。
    map_explicit: true,
    default: $("#cfgOrgRegionDefault") ? $("#cfgOrgRegionDefault").value.trim() : "",
    dirs: t.dirs,
    split: {
      mode: ($("#cfgOrgSplitOn") && !$("#cfgOrgSplitOn").checked)
        ? "off"
        : ($("#cfgOrgSplitMode") ? $("#cfgOrgSplitMode").value : "auto"),
      male: $("#cfgOrgSplitMale") ? $("#cfgOrgSplitMale").value.trim() : "",
      female: $("#cfgOrgSplitFemale") ? $("#cfgOrgSplitFemale").value.trim() : "",
      group: $("#cfgOrgSplitGroup") ? $("#cfgOrgSplitGroup").value.trim() : "",
    },
  };
}

export function escapeAttr(s) {
  return String(s == null ? "" : s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
}

MLD.cmd.on("tools.catDirRowsFromConfig", catDirRowsFromConfig);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tools = MLD.tools || {};
Object.assign(MLD.tools, { catDirRowsFromConfig, catDirSeedRows, escapeAttr, orgCategoryTablePayload, orgRegionsPayload });
