/*
 * @export intake: intakeAlbumAll, markIntake, markIntakeAlbum, revertIntakeAlbum
 * @import core: api, toast
 * @import i18n: tr
 * @import cmd: run
 * @import intake: intakeAlbumItems, intakeAlbumKey, intakeAlbumName
 * @import settings: refreshData
 */
(function (MLD) {
const S = MLD.state;
const { api, toast } = MLD.core;
const { tr } = MLD.i18n;
const { intakeAlbumKey, intakeAlbumName, intakeAlbumItems } = MLD.intake;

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
    MLD.cmd.run("intake.loadQueue");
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
  await MLD.cmd.run("intake.loadQueue");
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
  MLD.cmd.run("intake.loadQueue");
}

/* 最近入库确认：单条确认、整张确认与整张撤销。 */
Object.assign(MLD.intake, {
  markIntake, intakeAlbumAll, markIntakeAlbum, revertIntakeAlbum,
});
})(window.MLD = window.MLD || {});
