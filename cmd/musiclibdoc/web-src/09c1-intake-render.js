(function (MLD) {
const S = MLD.state;
const { $$, $ } = MLD.dom;
const { esc } = MLD.core;
const { tr, trOrganizeNote } = MLD.i18n;
const { loadIntakeQueue, intakeItemById, intakeTitleOf, intakeAlbumKey, intakeAlbumName, intakeAlbumItems, intakeSideTag, revertIntake, ignoreIntake } = MLD.intake;

function renderIntakeScopeTabs() {
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "pending";
  const pendingN = $("#intakePendingN");
  const confirmedN = $("#intakeConfirmedN");
  if (pendingN) pendingN.textContent = String(Number(S.intakeCount || 0));
  if (confirmedN) confirmedN.textContent = String(Number(S.intakeConfirmedCount || 0));
  $$("#intakeScopeTabs [data-intake-scope]").forEach(btn => {
    const active = btn.getAttribute("data-intake-scope") === scope;
    btn.classList.toggle("primary", active);
    btn.classList.toggle("ghost", !active);
  });
}

function renderIntakeList() {
  const box = $("#toolTree");
  if (!box) return;
  if (S.intakeQueue === null) { box.innerHTML = `<div class="empty">${tr("读取失败，重新进入本页重试。")}</div>`; return; }
  if (S.intakeQueue === undefined) { box.innerHTML = `<div class="empty">${tr("正在读取最近入库…")}</div>`; return; }
  const items = S.intakeQueue || [];
  if (!items.length) {
    box.innerHTML = S.intakeScope === "confirmed"
      ? `<div class="empty">${tr("还没有已确认的记录。点过「标记无误」的曲目会出现在这里，30 天内仍可取消确认或撤销。")}</div>`
      : `<div class="empty">${tr("没有待确认的自动入库曲目。")}</div>`;
    return;
  }
  let html = "";
  const seenKeys = new Set();
  for (const it of items) {
    const key = intakeAlbumKey(it);
    if (!seenKeys.has(key)) {
      const n = Number(it.album_count || items.filter(x => intakeAlbumKey(x) === key).length);
      html += `<div class="hint" style="padding:8px 10px 2px;font-size:12px;font-weight:600;opacity:.85">`
        + `${esc(intakeAlbumName(it))} <span style="font-weight:400;opacity:.7">· ${tr("{n} 首", { n })}</span></div>`;
      seenKeys.add(key);    }
    html += `<button class="tool-folder${it.id === S.intakeSel ? " active" : ""}" data-intake-id="${esc(it.id)}" title="${esc(it.dst || "")}">` +
      `${esc(intakeTitleOf(it))}<span class="n">${esc(intakeSideTag(it))}</span></button>`;
  }
  if (S.intakeHasMore) {
    html += `<div class="hint" style="padding:10px 10px 4px;text-align:center">`
      + `${tr("已加载 {loaded} / {total} 条", { loaded: items.length, total: Number(S.intakeTotal || 0) })}</div>`
      + `<div style="padding:0 10px 10px"><button class="btn ghost" id="intakeMore" style="width:100%">${tr("加载更早")}</button></div>`;
  }
  box.innerHTML = html;
  const more = $("#intakeMore");
  if (more) more.addEventListener("click", () => {
    more.disabled = true;
    more.textContent = tr("加载中…");
    loadIntakeQueue(true);
  });
}

function renderIntakeDetail() {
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
  if (btnDst) btnDst.addEventListener("click", () => MLD.intake.saveIntakePath(it));
  const btnTag = $("#intakeEditTags");
  if (btnTag) btnTag.addEventListener("click", () => MLD.intake.openIntakeTagEditor(it));
  const btnMark = $("#intakeMark");
  if (btnMark) btnMark.addEventListener("click", () => MLD.intake.markIntake(it, confirmed));
  const btnRev = $("#intakeRevertOne");
  if (btnRev) btnRev.addEventListener("click", () => revertIntake(it.id));
  const btnIgn = $("#intakeIgnoreOne");
  if (btnIgn) btnIgn.addEventListener("click", () => ignoreIntake(it.id));
  const btnMarkAl = $("#intakeMarkAlbum");
  if (btnMarkAl) btnMarkAl.addEventListener("click", () => MLD.intake.markIntakeAlbum(it, confirmed));
  const btnRevAl = $("#intakeRevertAlbum");
  if (btnRevAl) btnRevAl.addEventListener("click", () => MLD.intake.revertIntakeAlbum(it));
}

/* 最近入库列表与详情渲染。 */
Object.assign(MLD.intake, {
  renderIntakeScopeTabs, renderIntakeList, renderIntakeDetail,
});
})(window.MLD = window.MLD || {});
