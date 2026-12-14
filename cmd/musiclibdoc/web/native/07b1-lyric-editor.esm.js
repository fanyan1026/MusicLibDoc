/* 原生 ES module 构建产物（源：web-src/07b1-lyric-editor.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./07-modal.esm.js";

/*
 * @export ui: openEditor, saveEditor
 * @import core: esc, toast
 * @import dom: $, $$
 * @import i18n: tr, trApiItem

 * @import net: api

 * @import ui: hideModal, isCurrentModalRequest, showModal
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $$, $ } from "./01-core.esm.js";
import { esc, toast } from "./01-core.esm.js";
const { tr, trApiItem } = MLD.i18n;import { showModal, hideModal, isCurrentModalRequest } from "./07-modal.esm.js";

export async function openEditor(trackId) {
  let d;
  try { d = await MLD.net.api("/api/lrc/edit?track_id=" + encodeURIComponent(trackId)); }
  catch (e) { return toast(tr("读取歌词失败：{error}", { error: e.message }), "err"); }
  const st = d.stats || {};
  const samples = (st.bad_samples || []).map((b, i) =>
    `<button class="chip" data-jump="${b.line}">${tr("第 {n} 行", { n: b.line })}</button>`).join("");
  // 记住这次弹窗的序号：保存是异步的，中途用户可能关掉或换成另一首歌的编辑框。
  const req = showModal(tr("编辑歌词"), d.track.name, `
    <div class="ed-meta">
      <span>${tr("编码：{enc}{convert}", { enc: `<b>${esc((d.lrc_info && d.lrc_info.encoding) || tr("无歌词"))}</b>`, convert: d.lrc_info && d.lrc_info.needs_convert ? tr(" · 建议保存为 UTF-8") : "" })}</span>
      <span>${tr("行数：{n}", { n: `<b id="edLines">${st.lines || 0}</b>` })}</span>
      <span>${tr("疑似乱码：{n} 行", { n: `<b style="color:${st.bad_lines ? "var(--amber)" : "var(--lime)"}">${st.bad_lines || 0}</b>` })}</span>
      <span class="muted" title="${esc(d.path || "")}">${esc((d.path || tr("（还没有歌词文件，保存即新建）")).split(/[\\/]/).pop())}</span>
    </div>
    ${samples ? `<div class="ed-bad">${tr("跳到乱码行：{chips}", { chips: samples })}</div>` : ""}
    <div class="ed-tools">
      <input id="edFind" placeholder="${tr("乱码原文（可只填那个字）")}">
      <input id="edRepl" placeholder="${tr("替换成")}">
      <button id="edAll">${tr("全部替换")}</button>
      <label class="chk"><input type="checkbox" id="edRegex"> ${tr("正则")}</label>
    </div>
    <textarea id="lrcText" class="lrc-edit" spellcheck="false" placeholder="${tr("每行格式：[00:12.34]歌词文本")}">${esc(d.text || "")}</textarea>
    <div class="ed-foot">
      <span class="muted" id="edStat">${tr("{lines} 行 / {chars} 字符", { lines: st.lines || 0, chars: (d.text || "").length })}</span>
      <span style="flex:1"></span>
      <button id="edReload">${tr("重新载入")}</button>
      <button id="edDry" class="ghost">${tr("仅预检")}</button>
      <button id="edSave" class="primary">${tr("保存歌词")}</button>
    </div>`);
  const ta = $("#lrcText");
  const stat = () => {
    const lines = ta.value.split("\n").length;
    $("#edStat").textContent = tr("{lines} 行 / {chars} 字符", { lines, chars: ta.value.length });
    $("#edLines").textContent = lines;
  };
  ta.addEventListener("input", stat);
  $$("#modalBody [data-jump]").forEach(b => b.addEventListener("click", () => {
    const n = parseInt(b.getAttribute("data-jump"), 10);
    const lines = ta.value.split("\n");
    let pos = 0;
    for (let i = 0; i < n - 1 && i < lines.length; i++) pos += lines[i].length + 1;
    ta.focus();
    ta.setSelectionRange(pos, pos + (lines[n - 1] || "").length);
    ta.scrollTop = Math.max(0, (n - 3) * 22);
    toast(tr("已选中第 {n} 行", { n }), "ok");
  }));
  $("#edAll").addEventListener("click", () => {
    const find = $("#edFind").value;
    const repl = $("#edRepl").value;
    if (!find) return toast(tr("先填要替换的原文"), "err");
    let out, hits = 0;
    if ($("#edRegex").checked) {
      try {
        const re = new RegExp(find, "g");
        out = ta.value.replace(re, () => { hits++; return repl; });
      } catch (e) { return toast(tr("正则不合法：{error}", { error: e.message }), "err"); }
    } else {
      out = ta.value.split(find).join(repl);
      hits = ta.value.split(find).length - 1;
    }
    ta.value = out;
    stat();
    toast(hits ? tr("替换了 {n} 处", { n: hits }) : tr("没找到这段文字"), hits ? "ok" : "err");
  });
  $("#edReload").addEventListener("click", () => openEditor(trackId));
  $("#edDry").addEventListener("click", e => saveEditor(trackId, ta.value, true, req, e.currentTarget));
  $("#edSave").addEventListener("click", e => saveEditor(trackId, ta.value, false, req, e.currentTarget));
}

export async function saveEditor(trackId, text, dryRun, req, btn) {
  // 重入保护：写盘+校验要几秒，双击「保存」会重复提交两次 /api/lrc/save；
  // 两个按钮一起禁用，任意一个在途时直接忽略后续点击。
  const btns = [$("#edDry"), $("#edSave")].filter(Boolean);
  if (btns.some(b => b.disabled) || (btn && btn.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  const reqId = req == null ? MLD.shared.modalRequestSeq : req;
  try {
    const r = await MLD.net.api("/api/lrc/save", { method: "POST", body: JSON.stringify({ id: trackId, text, dry_run: dryRun }) });
    // 保存结果文案优先按后端 message_code 本地化；旧后端没有码时回退中文查表。
    const savedMsg = trApiItem({ code: r.message_code, params: r.message_params, message: r.message });
    // 保存期间用户可能已经关掉这个编辑框、又打开了另一首歌：
    // 这时只如实提示这次保存的结果，绝不能替用户关掉新弹窗，也不按旧数据刷新界面。
    if (!isCurrentModalRequest(reqId)) {
      toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
      if (!dryRun && r.job && r.job.id) MLD.cmd.run("jobs.watch", r.job);
      return;
    }
    toast(savedMsg + (dryRun ? "" : tr("（{lines} 行 / {bytes} 字节，已转 UTF-8）", { lines: r.lines, bytes: r.bytes })), "ok");
    if (!dryRun) {
      hideModal();
      if (r.job && r.job.id) MLD.cmd.run("jobs.watch", r.job);
      await MLD.cmd.run("settings.refreshData");
    }
  } catch (e) { toast(tr("保存失败：{error}", { error: e.message }), "err"); }
  finally { btns.forEach(b => { b.disabled = false; }); }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openEditor, saveEditor });
