/* 原生 ES module 构建产物（源：web-src/09a2-services.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export services: loadSourceHealth, renderSourceHealth
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr, trApiItem
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, api, toast } from "./01-core.esm.js";
const { tr, trApiItem } = MLD.i18n;/* 接口状态 / 体检 */
const SRC_STATE = {
  ok: { text: tr("正常"), cls: "ok" },
  empty: { text: tr("无结果"), cls: "warn" },
  degraded: { text: tr("被风控降级"), cls: "bad" },
  down: { text: tr("不可用"), cls: "bad" },
  warn: { text: tr("受限"), cls: "warn" },
  unknown: { text: tr("未检测"), cls: "" },
};

export function renderSourceHealth(d) {
  const box = $("#srcHealth");
  if (!box) return;
  const list = (d && d.sources) || {};
  const names = Object.keys(list);
  if (!names.length) { box.innerHTML = `<span class="muted">${tr("尚未检测")}</span>`; return; }
  box.innerHTML = names.map(n => {
    const s = list[n] || {};
    const st = SRC_STATE[s.state] || SRC_STATE.unknown;
    const when = s.ts ? new Date(s.ts * 1000).toLocaleTimeString() : "";
    return `<div class="src-row">
      <span class="src-name">${esc(n)}</span>
      <span class="src-tag ${st.cls}">${st.text}</span>
      <span class="src-msg">${esc(trApiItem({ code: s.message_code, params: s.message_params, message: s.message }))}</span>
      <span class="src-time">${esc(when)}</span>
    </div>`;
  }).join("");
}

export async function loadSourceHealth(probe) {
  const box = $("#srcHealth");
  if (probe && box) box.innerHTML = `<span class="muted"><span class="spin"></span>${tr("正在请求三个源…")}</span>`;
  try {
    const d = await api("/api/sources" + (probe ? "?probe=1" : ""));
    renderSourceHealth(d);
    if (probe) {
      const sample = d.sample || {};
      toast(tr("体检完成：网易云 {netease} 条，QQ {qq} 条，QQ 歌词{status}", {
        netease: sample.netease || 0,
        qq: sample.qq || 0,
        status: sample.qq_lyric ? tr("正常") : tr("失败"),
      }));
    }
  } catch (e) {
    if (box) box.innerHTML = `<span class="muted">${tr("检测失败：{error}", { error: esc(e.message) })}</span>`;
  }
}

/* 接口源健康与 Cookie：共享同一个 MLD.services 命名空间。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { loadSourceHealth, renderSourceHealth });
