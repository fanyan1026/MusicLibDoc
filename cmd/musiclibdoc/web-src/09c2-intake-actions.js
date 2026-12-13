(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trOrganizeNote } = MLD.i18n;
const { loadIntakeQueue, intakeTitleOf, intakeAlbumKey, intakeAlbumName, intakeAlbumItems } = MLD.intake;
const { renderIntakeScopeTabs, renderIntakeList, renderIntakeDetail } = MLD.intake;

function initIntakeTool() {
  MLD.tools.renderToolFolders();
  renderIntakeScopeTabs();
  // 进入页面先丢掉上一次的局部缓存：不在页面时只拉 1 条用于计数，
  // 直接拿它渲染会把完整队列画成一首。
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeList();
  renderIntakeDetail();
  loadIntakeQueue();
}

function setIntakeScope(scope) {
  const next = scope === "confirmed" ? "confirmed" : "pending";
  if (S.intakeScope === next) return;
  S.intakeScope = next;
  S.intakeSel = null;
  S.intakeQueue = undefined;
  S.intakeOffset = 0;
  S.intakeHasMore = false;
  S.intakeTotal = 0;
  renderIntakeScopeTabs();
  renderIntakeList();
  renderIntakeDetail();
  loadIntakeQueue();
}

function intakeResBox() { return $("#intakeRes"); }

async function saveIntakePath(it) {
  const input = $("#intakeDst");
  const res = intakeResBox();
  const dst = input ? input.value.trim() : "";
  if (!dst) { if (res) { res.style.color = "#c0392b"; res.textContent = tr("路径不能为空"); } return; }
  if (dst === it.dst) { if (res) { res.style.color = ""; res.textContent = tr("路径没有变化"); } return; }
  const ask = tr("把这首歌从\n{src}\n移动到\n{dst}\n\n歌词会一起移动，库里已有同名文件时不会覆盖。确定？", { src: it.dst, dst });
  if (!window.confirm(ask)) return;
  if (res) { res.style.color = ""; res.textContent = tr("移动中…"); }
  try {
    const d = await api("/api/intake/move", { method: "POST", body: JSON.stringify({ id: it.id, dst }) });
    if (!d || d.status !== "placed") {
      if (res) { res.style.color = "#a8720a"; res.textContent = tr("未移动：{why}", { why: (d && (trOrganizeNote(d) || d.status)) || tr("未知原因") }); }
      return;
    }
    toast(tr("已移动，正在重新扫描曲库更新索引"));
    await loadIntakeQueue();
    triggerIntakeScan();
  } catch (e) {
    // 错误提示必须用 toast：#intakeRes 会被随后的 renderIntakeDetail 整体重建，
    // 写在节点上的文字会瞬间消失。
    const msg = (e && e.message) || String(e);
    if (Number(e && e.status) === 409) {
      toast(msg, "warn");
    } else {
      toast(tr("移动失败：{error}", { error: msg }), "err");
    }
    await loadIntakeQueue();
  }
}

function triggerIntakeScan() {
  // 移动/改标签后曲库索引还指着旧路径或旧标签，必须重扫一次才对得上。
  if (typeof MLD.actions.startJob !== "function") return;
  MLD.actions.startJob(api("/api/scan", { method: "POST", body: JSON.stringify({ bi: S.bi || "std" }) }), tr("扫描曲库"));
}

function openIntakeTagEditor(it) {
  const val = (x) => esc(x == null ? "" : String(x));
  MLD.ui.showModal(tr("修改标签"), intakeTitleOf(it), `
    <div class="hint">${tr("直接写进这个音频文件的标签；保存后会自动重新扫描曲库。想换位置请用「保存新路径」，改标签不会移动文件。")}<b>${tr("留空或没改的字段不会写入")}</b>${tr("，所以不会误清掉文件里原有的年份、音轨号。框里的值来自曲库索引，可能与文件里的旧标签有出入，确认后再保存。")}</div>
    <div class="tag-form">
      <label class="vfield wide"><span class="vlabel">${tr("标题")}</span><input id="intakeTagTitle" type="text" value="${val(it.tag_title || it.title)}"></label>
      <label class="vfield"><span class="vlabel">${tr("演唱者")}</span><input id="intakeTagArtist" type="text" value="${val(it.tag_artist || it.artist)}"></label>
      <label class="vfield"><span class="vlabel">${tr("专辑艺人")}</span><input id="intakeTagAlbumArtist" type="text" value="${val(it.album_artist_tag || it.artist)}"></label>
      <label class="vfield wide"><span class="vlabel">${tr("专辑")}</span><input id="intakeTagAlbum" type="text" value="${val(it.tag_album || it.album)}"></label>
      <label class="vfield"><span class="vlabel">${tr("音轨号")}</span><input id="intakeTagTrack" type="text" value="${val(it.track_no)}"></label>
      <label class="vfield"><span class="vlabel">${tr("碟号")}</span><input id="intakeTagDisc" type="text" value="${val(it.disc)}"></label>
    </div>`,
  `<button class="btn ghost" id="intakeTagCancel">${tr("取消")}</button><button class="btn primary" id="intakeTagSave">${tr("保存标签")}</button>`);
  $("#intakeTagCancel").addEventListener("click", () => MLD.ui.hideModal());
  $("#intakeTagSave").addEventListener("click", async () => {
    const btn = $("#intakeTagSave");
    // 只发改过的非空字段：留空/没动的一律不传，避免把文件里原有标签（如年份、音轨号）清掉。
    const cur = {
      title: it.tag_title || it.title || "",
      artist: it.tag_artist || it.artist || "",
      album_artist: it.album_artist_tag || it.artist || "",
      album: it.tag_album || it.album || "",
      track: it.track_no || "",
      disc: it.disc || "",
    };
    const form = {
      title: $("#intakeTagTitle").value.trim(),
      artist: $("#intakeTagArtist").value.trim(),
      album_artist: $("#intakeTagAlbumArtist").value.trim(),
      album: $("#intakeTagAlbum").value.trim(),
      track: $("#intakeTagTrack").value.trim(),
      disc: $("#intakeTagDisc").value.trim(),
    };
    const body = { src: it.dst };
    for (const k of Object.keys(form)) {
      if (form[k] && form[k] !== cur[k]) body[k] = form[k];
    }
    if (Object.keys(body).length === 1) {
      toast(tr("没有改动，标签未写入"), "warn");
      return;
    }
    btn.disabled = true;
    try {
      await api("/api/organize/tags", { method: "POST", body: JSON.stringify(body) });
      MLD.ui.hideModal();
      toast(tr("标签已保存，正在重新扫描曲库"));
      loadIntakeQueue();
      triggerIntakeScan();
    } catch (e) {
      btn.disabled = false;
      toast(e.message || tr("保存标签失败"), "err");
    }
  });
}

async function markIntake(it, unconfirm) {
  const ask = unconfirm
    ? tr("取消这条确认？它会回到「待确认」列表，记录和文件都不动。")
    : tr("确认这条落位没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。");
  if (!window.confirm(ask)) return;
  try {
    await api("/api/intake/mark", {
      method: "POST",
      body: JSON.stringify({ id: it.id, review: unconfirm ? "" : "ok" }),
    });
    toast(unconfirm ? tr("已取消确认，记录回到待确认列表") : tr("已标记，记录在「已确认」里，可随时撤销"));
    loadIntakeQueue();
  } catch (e) {
    alert(e.message || (unconfirm ? tr("取消确认失败") : tr("标记失败")));
  }
}

// 整张操作不能只处理当前分页里的半张专辑：页边界所在的专辑要再拉一次完整集合。
// 补拉失败或拿到的条数少于 album_count 时直接报错，不能拿已加载的子集假装整张。
async function intakeAlbumAll(it) {
  const loaded = intakeAlbumItems(it);
  const want = Number(it.album_count || 0);
  if (want <= loaded.length) return loaded;
  try {
    const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=0`);
    const key = intakeAlbumKey(it);
    const full = (d.items || []).filter(x => intakeAlbumKey(x) === key);
    if (full.length < want) {
      throw new Error(tr("只读到 {got} 首，应有 {want} 首，请刷新后重试", { got: full.length, want }));
    }
    return full;
  } catch (e) {
    throw new Error(tr("无法读取完整专辑：{why}", { why: (e.message || tr("未知错误")) }), { cause: e });
  }
}

// 整张确认/取消确认：同一目录的曲目一次处理完，省得一张专辑点十几遍。
async function markIntakeAlbum(it, unconfirm) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  const ask = unconfirm
    ? tr("取消「{album}」这 {n} 首的确认？它们会整张回到待确认列表，文件和记录都不动。", { album: intakeAlbumName(it), n: total })
    : tr("确认「{album}」这 {n} 首落位都没问题？确认后会从待确认列表移到「已确认」，记录仍保留，随时可撤销或取消确认。", { album: intakeAlbumName(it), n: total });
  if (!window.confirm(ask)) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/mark", {
        method: "POST",
        body: JSON.stringify({ id: x.id, review: unconfirm ? "" : "ok" }),
      });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || (unconfirm ? tr("取消确认失败") : tr("标记失败"));
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张{action}完成：成功 {done} 首{failPart}", {
    action: unconfirm ? tr("取消确认") : tr("标记"), done, failPart,
  }), fail ? "warn" : "ok");
  await loadIntakeQueue();
}

// 整张撤销：逐条搬回原位置；已刮削/文件已不在的记录会失败并说明，不影响其他首。
async function revertIntakeAlbum(it) {
  let items;
  try {
    items = await intakeAlbumAll(it);
  } catch (e) {
    toast(e.message || tr("无法读取完整专辑"), "err");
    return;
  }
  if (!items.length) return;
  const total = items.length;
  if (!window.confirm(tr("把「{album}」这 {n} 首一起从音乐库搬回原来的位置？新建的空目录会一起清掉。", { album: intakeAlbumName(it), n: total }))) return;
  let done = 0, fail = 0, first = "";
  for (const x of items) {
    try {
      await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id: x.id }) });
      done++;
    } catch (e) {
      fail++;
      if (!first) first = (e && e.message) || tr("撤销失败");
    }
  }
  const failPart = fail ? tr("，失败 {n} 首（{error}）", { n: fail, error: first }) : "";
  toast(tr("整张撤销完成：成功 {done} 首{failPart}", { done, failPart }), fail ? "warn" : "ok");
  await MLD.settings.refreshData();
  loadIntakeQueue();
}

/* 最近入库动作：初始化、范围切换、改路径、标签、确认与整张操作。 */
Object.assign(MLD.intake, {
  initIntakeTool, setIntakeScope, saveIntakePath, triggerIntakeScan,
  openIntakeTagEditor, markIntake, intakeAlbumAll, markIntakeAlbum, revertIntakeAlbum,
});
})(window.MLD = window.MLD || {});
