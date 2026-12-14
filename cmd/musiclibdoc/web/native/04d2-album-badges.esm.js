/* 原生 ES module 构建产物（源：web-src/04d2-album-badges.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export main: albumIssueTags, albumNameLine, albumStateTags
 * @import core: esc
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc } from "./01-core.esm.js";
const { tr } = MLD.i18n;/* 专辑问题标签、名称附注与匹配状态徽标 */
export function albumIssueTags(al) {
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

export function albumNameLine(al) {
  // 专辑名以平台查到的结果为准；与文件夹名不同时把文件夹名作为线索附注
  const norm = al.name_source && al.dir_name && al.dir_name !== al.name
    ? `<small class="muted" style="display:block;font-size:11px">${tr("文件夹名：{name}", { name: esc(al.dir_name) })}${al.year ? " · " + al.year : ""}</small>`
    : "";
  return norm;
}

export function albumStateTags(al) {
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

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.main = MLD.main || {};
Object.assign(MLD.main, { albumIssueTags, albumNameLine, albumStateTags });
