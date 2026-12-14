/* 原生 ES module 构建产物（源：web-src/09c1-intake-detail.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09c0-intake-model.esm.js";
import "./09c2-intake-actions.esm.js";
import "./09c3-intake-tags.esm.js";
import "./09c4-intake-mark.esm.js";

/* 最近入库详情面板：右侧的目标路径、随行文件、专辑批量按钮与逐条操作按钮。
 * 列表渲染在 09c1-intake-render（加载晚于本段）；队列加载在 09c-intake。
 * @import cmd: on, run
 * @export intake: renderIntakeDetail
 * @import core: esc
 * @import dom: $
 * @import i18n: tr, trOrganizeNote
 * @import intake: intakeAlbumItems, intakeItemById, intakeSideTag, intakeTitleOf, markIntake, markIntakeAlbum, openIntakeTagEditor, revertIntakeAlbum, saveIntakePath
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr, trOrganizeNote } = MLD.i18n;import { $, esc } from "./01-core.esm.js";
import { intakeAlbumItems, intakeItemById, intakeSideTag, intakeTitleOf } from "./09c0-intake-model.esm.js";
import { saveIntakePath } from "./09c2-intake-actions.esm.js";
import { openIntakeTagEditor } from "./09c3-intake-tags.esm.js";
import { markIntake, markIntakeAlbum, revertIntakeAlbum } from "./09c4-intake-mark.esm.js";

const S = MLD.state;

export function renderIntakeDetail() {
  const body = $("#intakeDetail");
  if (!body) return;
  const it = intakeItemById(S.intakeSel);
  if (!it) {
    body.innerHTML = `<div class="hint">${S.intakeQueue && S.intakeQueue.length
      ? tr("从左边选一条记录。")
      : (S.intakeScope === "confirmed"
        ? tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，仍可取消确认或撤销。")
        : tr("目前没有待确认的自动入库曲目。自动整理或手动入库把文件放进库后，没确认过的会出现在这里。"))}</div>`;
    return;
  }
  const confirmed = it.review === "ok" || S.intakeScope === "confirmed";
  const when = (at) => {
    if (!at) return "";
    const d = new Date(at * 1000);
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const dd = String(d.getDate()).padStart(2, "0");
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    return `${mm}-${dd} ${hh}:${mi}`;
  };
  const side = (it.sidecars || []).length
    ? `<div class="hint" style="font-size:12px;margin-top:2px">${tr("随行文件：{files}（改路径时会一起走）", { files: (it.sidecars || []).map(esc).join(" · ") })}</div>`
    : "";
  const noteText = trOrganizeNote(it);
  const note = noteText ? `<div class="hint" style="font-size:12px;margin-top:2px">${esc(noteText)}</div>` : "";
  const siblings = intakeAlbumItems(it);
  const albumTotal = Number(it.album_count || siblings.length);
  const albumTools = albumTotal > 1
    ? `<div class="tool-actions" style="margin-top:8px;padding-top:8px;border-top:1px dashed rgba(127,127,127,.25)">
        <span class="hint" style="font-size:12px">${tr("这张专辑共 {n} 首{state}：", { n: albumTotal, state: confirmed ? tr("已确认") : tr("在队列里") })}</span>
        <button class="btn ghost" id="intakeMarkAlbum">${confirmed ? tr("整张取消确认") : tr("整张标记无误")}（${tr("{n} 首", { n: albumTotal })}）</button>
        <button class="btn ghost" id="intakeRevertAlbum">${tr("整张撤销")}（${tr("{n} 首", { n: albumTotal })}）</button>
      </div>`
    : "";
  body.innerHTML = `
    <div class="intake-head">
      <h3>${esc(intakeTitleOf(it))}</h3>
      <span class="org-badge ${it.track_status === "bad" ? "bad" : "ok"}">${esc(intakeSideTag(it))}</span>
    </div>
    <div class="hint" style="font-size:12px;margin-top:4px">${tr("入库时间 {time} · 专辑 {album}", {
      time: esc(when(it.at)),
      album: esc(it.album || tr("（未知）")),
    })}${it.lrc ? tr(" · 已有歌词") : ""}${confirmed ? tr(" · 已确认") : ""}</div>
    <label class="field" style="margin-top:10px">
      <span>${tr("当前路径（整条改，含文件名；必须在音乐库内，不会覆盖已有文件）")}</span>
      <input id="intakeDst" type="text" spellcheck="false" value="${esc(it.dst || "")}">
    </label>
    ${side}${note}
    <div class="tool-actions" style="margin-top:10px">
      <button class="btn primary" id="intakeSaveDst">${tr("保存新路径")}</button>
      <button class="btn ghost" id="intakeEditTags">${tr("改标签")}</button>
      <button class="btn ghost" id="intakeMark">${confirmed ? tr("取消确认") : tr("标记无误")}</button>
      <button class="btn ghost" id="intakeRevertOne">${tr("撤销入库")}</button>
      <button class="btn ghost" id="intakeIgnoreOne">${tr("忽略")}</button>
    </div>
    ${albumTools}
    <div class="hint" id="intakeRes" style="margin-top:8px"></div>`;
  const btnDst = $("#intakeSaveDst");
  if (btnDst) btnDst.addEventListener("click", () => saveIntakePath(it));
  const btnTag = $("#intakeEditTags");
  if (btnTag) btnTag.addEventListener("click", () => openIntakeTagEditor(it));
  const btnMark = $("#intakeMark");
  if (btnMark) btnMark.addEventListener("click", () => markIntake(it, confirmed));
  const btnRev = $("#intakeRevertOne");
  if (btnRev) btnRev.addEventListener("click", () => MLD.cmd.run("intake.revertIntake", it.id));
  const btnIgn = $("#intakeIgnoreOne");
  if (btnIgn) btnIgn.addEventListener("click", () => MLD.cmd.run("intake.ignoreIntake", it.id));
  const btnMarkAl = $("#intakeMarkAlbum");
  if (btnMarkAl) btnMarkAl.addEventListener("click", () => markIntakeAlbum(it, confirmed));
  const btnRevAl = $("#intakeRevertAlbum");
  if (btnRevAl) btnRevAl.addEventListener("click", () => revertIntakeAlbum(it));
}

/* 最近入库详情面板渲染。 */

MLD.cmd.on("intake.renderIntakeDetail", renderIntakeDetail);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { renderIntakeDetail });
