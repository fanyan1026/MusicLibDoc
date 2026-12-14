/* 原生 ES module 构建产物（源：web-src/05a1-album-pager.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export detail: pageMeta, pageNumbers, pagerHtml, setPager
 * @import cmd: run
 * @import dom: $
 * @import i18n: tr
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
const { tr } = MLD.i18n;const S = MLD.state;

/* 分页：专辑网格与曲目清单共用一套页码与翻页按钮。 */
export function pageMeta(total, page, size) {
  const pages = Math.max(1, Math.ceil(total / size));
  const cur = Math.min(Math.max(1, Number(page) || 1), pages);
  return { page: cur, pages, start: (cur - 1) * size, end: Math.min(total, cur * size) };
}

export function pageNumbers(cur, pages) {
  const out = [];
  const add = n => { if (!out.includes(n)) out.push(n); };
  add(1);
  const from = Math.max(2, cur - 2), to = Math.min(pages - 1, cur + 2);
  if (from > 2) out.push("...");
  for (let n = from; n <= to; n++) add(n);
  if (to < pages - 1) out.push("...");
  add(pages);
  return out;
}

// attr：grid 用 gpage，曲目清单用 spage，避免两套分页按钮互相抢事件
export function pagerHtml(page, pages, total, unit, attr) {
  if (!total) return "";
  if (pages <= 1) return `<div class="pager"><span class="pager-info">${tr("共 {total} {unit}", { total, unit })}</span></div>`;
  const nums = pageNumbers(page, pages).map(n => n === "..."
    ? '<span class="pager-gap">…</span>'
    : `<button class="mini page-btn ${n === page ? "active" : ""}" data-${attr}="${n}"${n === page ? ' aria-current="page"' : ""}>${n}</button>`).join("");
  return `<div class="pager">
    <button class="mini page-btn" data-${attr}="${page - 1}"${page <= 1 ? " disabled" : ""}>${tr("上一页")}</button>
    ${nums}
    <button class="mini page-btn" data-${attr}="${page + 1}"${page >= pages ? " disabled" : ""}>${tr("下一页")}</button>
    <span class="pager-info">${tr("第 {page}/{pages} 页 · 共 {total} {unit}", { page, pages, total, unit })}</span>
  </div>`;
}

export function setPager(html) {
  const el = $("#pageFoot");
  if (!el) return;
  el.innerHTML = html || "";
  el.classList.toggle("hidden", !html);
  if (!el.dataset.bound) {
    el.dataset.bound = "1";
    el.addEventListener("click", e => {
      const btn = e.target.closest("[data-gpage],[data-spage]");
      if (!btn || btn.disabled) return;
      const p = Number(btn.getAttribute("data-gpage") || btn.getAttribute("data-spage"));
      if (!Number.isFinite(p)) return;
      if (btn.hasAttribute("data-gpage")) {
        S.gridPage = p;
        MLD.cmd.run("detail.renderGrid");
      } else {
        S.statPage = p;
        // 目录模式下分页必须重绘目录曲目列表；以前固定走「统计结果」那一路，
        // 会在 statKind 为空时回退成「全库警告列表」，把主视图换掉。
        if (S.sideTab === "dir") MLD.cmd.run("library.renderDirTracks");
        else MLD.cmd.run("library.renderTrackResults");
      }
      window.scrollTo({ top: 0, behavior: "smooth" });
    });
  }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.detail = MLD.detail || {};
Object.assign(MLD.detail, { pageMeta, pageNumbers, pagerHtml, setPager });
