/* 原生 ES module 构建产物（源：web-src/05b-track-card.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./05b1-track-action-plan.esm.js";

/* 曲目卡片与按钮模板。动作计划（主/次/更多动作怎么算）在 05b1，加载晚于本段，
 * 因此按钮渲染只在调用时取 trackActionPlan。
 * @export detail: albumTrackCardHtml, albumTrackToolsHtml, trackActionButtons
 * @import core: esc
 * @import detail: trackActionPlan
 * @import i18n: tr, trIssueLabel, trLyricReview, trServer
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trIssueLabel, trLyricReview, trServer } = MLD.i18n;import { esc } from "./01-core.esm.js";
import { trackActionPlan } from "./05b1-track-action-plan.esm.js";

const S = MLD.state;

export function trackActionButtons(t, dataAttr, opts) {
  const plan = trackActionPlan(t, opts);
  const btn = (x, primary) =>
    `<button class="btn small ${primary ? "primary-ghost" : "ghost"}" ${dataAttr}="${x.act}" data-track="${esc(t.id)}"${x.code ? ` data-code="${esc(x.code)}"` : ""}${x.disabled ? " disabled" : ""}${x.title ? ` title="${esc(x.title)}"` : ""}>${x.label}</button>`;
  const all = [plan.primary, plan.secondary, ...plan.more].filter(Boolean);
  return all.map((x, i) => btn(x, i === 0)).join("");
}

export function albumTrackToolsHtml(t) {
  return trackActionButtons(t, "data-act", { showAlbum: false });
}

export function albumTrackCardHtml(t, al) {
  const st = ({ bad: tr("严重"), warn: tr("警告"), ok: tr("正常") })[t.status] || esc(t.status || "");
  const meta = [];
  if (t.duration) meta.push(Number(t.duration).toFixed(0) + "s");
  if (t.title) meta.push(esc(t.title));
  if (t.artist_raw && t.artist_raw !== al.artist) meta.push(tr("艺人 {name}", { name: esc(t.artist_raw) }));
  if (t.compare && t.compare.verdict) {
    const verdict = {
      same: tr("与平台一致"), local_better: tr("本地更优"), remote_better: tr("平台更优"),
      text_wrong: tr("正文不符"), doubt: tr("存疑"), axis_ok: tr("时间轴达标"), axis_short: tr("时间轴偏短")
    }[t.compare.verdict] || t.compare.verdict;
    const color = ["doubt", "text_wrong", "axis_short"].includes(t.compare.verdict) ? "var(--amber)" : "var(--muted)";
    meta.push(`<span title="${esc(trServer(t.compare.detail || ""))}" style="color:${color}">${tr("已比对：{verdict}", { verdict: esc(verdict) })}</span>`);
  }
  if (t.instrumental) meta.push(tr("纯音乐"));
  if (t.lyric_review) meta.push(`<span style="color:var(--amber)" title="${esc(trLyricReview(t))}">${tr("待确认")}</span>`);
  if (t.perfect) meta.push(`<span style="color:var(--lime)">${tr("已处理")}</span>`);
  if (t.notbilingual) meta.push(`<span style="color:var(--muted)" title="${tr("人工标记：这首不按双语处理")}">${tr("非双语")}</span>`);
  if (t.verify && ["ok", "warn", "wrong"].includes(t.verify.status)) {
    const vs = t.verify.status === "wrong" ? tr(" 错配") : (t.verify.status === "warn" ? tr(" 疑似") : "");
    meta.push(`<span style="color:${t.verify.status === "ok" ? "var(--lime)" : "var(--amber)"}">${tr("已核对{state} {pct}%", { state: vs, pct: Math.round((t.verify.sim || 0) * 100) })}</span>`);
  }
  const safeIssues = t.issues || [];
  const issues = safeIssues.length ? `<div class="album-issues">${safeIssues.map(i =>
    `<span class="issue ${i.level === "high" ? "bad" : ""}${i.level === "info" ? " info" : ""}" title="${esc(trServer(i.detail))}">${i.level === "info" ? tr("提醒 · ") : ""}${esc(trIssueLabel(i))}<small> · ${esc(trServer(i.detail))}</small></span>`).join("")}</div>`
    : `<div class="sr-sub muted">${tr("无问题")}</div>`;
  const disc = (al.discs || 0) > 1 ? `<small class="muted">${tr("CD{disc} · {track}　", { disc: t.disc || 1, track: esc(t.track_no || "") })}</small>` : "";
  return `<div class="stat-row album-track">
    <div class="sr-check"><input type="checkbox" data-tk="${t.id}" ${S.selTracks.has(t.id) ? "checked" : ""} aria-label="${tr("选择 {name}", { name: esc(t.name) })}"></div>
    <div class="sr-main">
      <div class="sr-name">${disc}${esc(t.name)}</div>
      <div class="sr-sub">${meta.join(" · ")}</div>
      ${issues}
    </div>
    <div class="sr-mid"><span class="sr-status"><span class="status-dot ${esc(t.status)}"></span>${esc(st)}</span></div>
    <div class="sr-tools">${albumTrackToolsHtml(t)}</div>
  </div>`;
}

/* 曲目卡片模板。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { albumTrackCardHtml, albumTrackToolsHtml, trackActionButtons });
