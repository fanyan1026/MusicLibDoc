/* 原生 ES module 构建产物（源：web-src/01b-platforms.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export platforms: albumPlatformChoices, cookiePlatforms, loadPlatforms, platLabel, providerKeys
 * @import core: api
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { api } from "./01-core.esm.js";
const { tr } = MLD.i18n;/*
 * 平台清单的唯一事实来源是后端注册表：GET /api/sources 的 list 字段
 * （name / label / aliases / cookie_key / enabled / caps）。
 *
 * 新增平台时后端注册一行，前端的平台标签、「只查某平台」选项、来源体检
 * 都会跟着变；前端不再抄一份平台名，也就不会出现「后端加了、页面没有」。
 */
let PLATS = [];
let loading = null;

export function platforms() {
  return PLATS;
}

export function providerKeys() {
  return PLATS.map(p => p.name);
}

/* 拉一次就够：注册表在一次运行里不会变，失败时保留空表（调用方兜底）。 */
export async function loadPlatforms() {
  if (loading) return loading;
  loading = (async () => {
    try {
      const d = await api("/api/sources");
      PLATS = Array.isArray(d && d.list) ? d.list : [];
    } catch (e) {
      PLATS = [];
    }
    return PLATS;
  })();
  return loading;
}

function findBy(v) {
  const s = String(v || "");
  if (!s) return null;
  return PLATS.find(p => p.name === s || p.label === s ||
    (Array.isArray(p.aliases) && p.aliases.includes(s))) || null;
}

/* 展示名：后端 label 本身就是中文展示名；查不到时把原值当标签，
 * 这样新平台即使前端没有翻译词条，也不会显示成英文键名。 */
export function platLabel(v) {
  const hit = findBy(v);
  return tr(hit ? hit.label : String(v || ""));
}

/* 「手动查版本」的可选平台：只列真正有专辑能力的源，取值用注册表 name。 */
export function albumPlatformChoices() {
  return PLATS.filter(p => p.caps && p.caps.album);
}

/* 需要 Cookie 的平台（cookie_key 非空）：设置页按它生成 Cookie 行。
 * suffix 取 cookie_key 首字母大写，沿用既有的 cfgCookieNetease / cfgCookieQq。 */
export function cookiePlatforms() {
  return PLATS.filter(p => p.cookie_key).map(p => ({
    key: p.cookie_key,
    suffix: String(p.cookie_key).charAt(0).toUpperCase() + String(p.cookie_key).slice(1),
    label: p.label,
    hint: p.cookie_hint || "",
  }));
}



/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.platforms = MLD.platforms || {};
Object.assign(MLD.platforms, { albumPlatformChoices, cookiePlatforms, loadPlatforms, platLabel, providerKeys });
