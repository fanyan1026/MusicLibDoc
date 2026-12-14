/* 原生 ES module 构建产物（源：web-src/09b0-organize-ops.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09b-organize.esm.js";
import "./09b4-organize-labels.esm.js";

/*
 * @export organize: organizeAlbum, organizeOne
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr, trOrganizeNote, trResponseWarning
 * @import cmd: run
 * @import organize: orgAlbumKey, orgCanPlace, orgDropItem, previewOrganize
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trOrganizeNote, trResponseWarning } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { orgDropItem, previewOrganize } from "./09b-organize.esm.js";
import { orgAlbumKey, orgCanPlace } from "./09b4-organize-labels.esm.js";

const S = MLD.state;
// 分组 key / 可入库判定在 09b4 里，加载晚于本段，运行时再取。

/* 自动整理的单条 / 整张执行：提交前确认，结果逐行回写。 */
/* 手动入库：单条确认。目标路径以输入框里的为准，服务端会再校验
 * 「在库内 / 扩展名一致 / 源存在」；覆盖需要显式确认，只影响这一条。
 */
export async function organizeOne(src, dst, overwrite, row) {
  const res = row ? row.querySelector(".org-res") : null;
  const btn = row ? row.querySelector("[data-orgsrc]") : null;
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  if (btn) btn.disabled = true;
  if (res) { res.style.color = ""; res.textContent = tr("入库中…"); }
  try {
    const d = await api("/api/organize/one", {
      method: "POST",
      body: JSON.stringify({ src, dst, overwrite: !!overwrite, delete_source: del }),
    });
    if (d && d.status === "placed") {
      const extra = d.sidecars ? tr("，随行 {n} 个", { n: d.sidecars }) : "";
      if (res) res.textContent = tr("已入库") + extra;
      // 成功就移除这一行，避免同一首被点两次
      if (row) row.remove();
      // 预览数据也要同步：否则切左侧文件夹时旧数据会把这一行画回来。
      orgDropItem(src, del);
      if (d.integrity_warning) {
        toast(trResponseWarning(d, "integrity"), "warn");
      }
      // 文件已落位但账本没保存 = 这次入库没有撤销记录，不能说「完全成功」。
      // d.ledger_warning 只含原因（后端不再带「文件已入库，但」），这里统一补语气。
      if (d.ledger_warning) {
        toast(tr("已入库，但{warning}", { warning: trResponseWarning(d, "ledger") }), "warn");
      }
      // 手动入库会进待确认队列，侧栏数字要立刻更新。
      MLD.cmd.run("intake.loadQueue");
      return;
    }
    const why = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
    if (res) { res.style.color = "#a8720a"; res.textContent = tr("未入库：{why}", { why }); }
    if (btn) btn.disabled = false;
  } catch (err) {
    if (res) { res.style.color = "#c0392b"; res.textContent = tr("入库失败：{error}", { error: (err && err.message) || err }); }
    if (btn) btn.disabled = false;
  }
}

// 整张专辑入库：只处理目标路径可算、不会覆盖同名文件的行；缺标签/冲突跳过。
export async function organizeAlbum(key, label, btn) {
  const all = ((S.orgPreviewData && S.orgPreviewData.items) || []).filter(it => orgAlbumKey(it) === key);
  const ok = all.filter(it => orgCanPlace(it));
  const skip = all.length - ok.length;
  if (!ok.length) {
    toast(tr("这张专辑没有可直接入库的曲目：先补标签或处理同名冲突"), "warn");
    return;
  }
  const del = $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true;
  const ask = tr("整张入库「{label}」\n\n可入库 {n} 首{skipPart}。", {
    label,
    n: ok.length,
    skipPart: skip ? tr("，跳过 {skip} 首（缺标签或同名冲突）", { skip }) : "",
  })
    + (del ? tr("校验通过后会删除源文件（可在「最近入库」撤销）。") : tr("源文件保留。"))
    + tr("\n\n继续？");
  if (!window.confirm(ask)) return;
  if (btn) { btn.disabled = true; btn.textContent = tr("入库中 {done}/{total}", { done: 0, total: ok.length }); }
  let done = 0, fail = 0, warn = 0;
  let firstErr = "", firstWarn = "";
  for (const it of ok) {
    const rowBtn = Array.from(document.querySelectorAll("[data-orgsrc]"))
      .find(b => b.getAttribute("data-orgsrc") === it.src);
    const row = rowBtn ? rowBtn.closest("tr") : null;
    // 批量入库也按用户当场改过的目标路径走，不能用预览时的旧值把改动吞了。
    const dstInput = row ? row.querySelector(".org-dst") : null;
    const dst = dstInput ? dstInput.value.trim() : it.dst;
    if (!dst) { fail++; if (!firstErr) firstErr = tr("目标路径为空"); continue; }
    try {
      const d = await api("/api/organize/one", {
        method: "POST",
        body: JSON.stringify({ src: it.src, dst, overwrite: false, delete_source: del }),
      });
      if (d && d.status === "placed") {
        done++;
        if (d.integrity_warning || d.ledger_warning) {
          warn++;
          if (!firstWarn) firstWarn = trResponseWarning(d, "integrity") || trResponseWarning(d, "ledger");
        }
        if (row) row.remove();
        orgDropItem(it.src, del);
      } else {
        fail++;
        if (!firstErr) firstErr = (d && (trOrganizeNote(d) || d.status)) || tr("未入库");
      }
    } catch (e) {
      fail++;
      if (!firstErr) firstErr = (e && e.message) || tr("请求失败");
    }
    if (btn) btn.textContent = tr("入库中 {done}/{total}", { done: done + fail, total: ok.length });
  }
  if (btn) btn.textContent = tr("整张入库");
  MLD.cmd.run("intake.loadQueue");
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: firstErr }) : "";
  const warnPart = warn ? tr("，{n} 首已入库但有警告：{warning}", { n: warn, warning: firstWarn }) : "";
  const skipPart = skip ? tr("，跳过 {n} 首", { n: skip }) : "";
  toast(tr("「{label}」入库完成：成功 {done} 首{failPart}{warnPart}{skipPart}", {
    label, done, failPart, warnPart, skipPart,
  }), fail || warn ? "warn" : "ok");
  // 重新算一遍预览，避免分组头统计和行数对不上。
  previewOrganize();
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.organize = MLD.organize || {};
Object.assign(MLD.organize, { organizeAlbum, organizeOne });
