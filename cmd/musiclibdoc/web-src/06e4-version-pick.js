/*
 * @export actions: pickAlbumVersion
 * @import actions: previewAlbumDownload
 * @import core: api, toast
 * @import dom: $$
 * @import i18n: tr
 * @import library: loadLibrary
 * @import main: renderMain
 * @import shared: modalRequestSeq
 * @import ui: hideModal, isCurrentModalRequest
 */
(function (MLD) {
const { $$ } = MLD.dom;
const { api, toast } = MLD.core;
const { tr } = MLD.i18n;
/* 选版提交：禁用候选按钮、记录平台映射、刷新曲库并衔接下载预览 */
async function pickAlbumVersion(albumId, v, q2, request) {
  // 连点不同版本会并发发多个 /api/album/name，最终存下哪个取决于服务端完成顺序，
  // 不一定是用户最后点的那个。提交期间把所有候选按钮一起禁用。
  const btns = $$("#modalBody [data-pick], #modalBody [data-manual], #vTrackFallback");
  if (btns.some(b => b.disabled)) return;
  btns.forEach(b => { b.disabled = true; });
  try {
    toast(tr("正在记录平台专辑匹配…"));
    const r = await api("/api/album/name", { method: "POST", body: JSON.stringify({
      album_id: albumId, name: v.name, artist: v.artist, year: v.year,
      source: v.source, album_meta_id: v.id, tracks_total: v.tracks_total,
      score: v.score || 0, title_rate: v.title_rate || 0,
      download: false,
    }) });
    if (!MLD.ui.isCurrentModalRequest(request)) return;
    MLD.ui.hideModal();
    const afterClose = MLD.shared.modalRequestSeq;
    await MLD.library.loadLibrary(); MLD.main.renderMain();
    const base = tr("已设为「{name}」{year}{songs}", {
      name: v.name,
      year: v.year ? tr("（{year}）", { year: v.year }) : "",
      songs: r.songs ? tr(" · 平台曲目 {n}", { n: r.songs }) : "",
    });
    toast(base);
    // 曲库刷新期间若已打开其它弹窗，旧选版流程不得再抢回弹窗。
    if (!q2.matchOnly && afterClose === MLD.shared.modalRequestSeq) MLD.actions.previewAlbumDownload(albumId, {});
  } catch (e) {
    toast(tr("设置失败：{error}", { error: e.message }), "err");
    if (MLD.ui.isCurrentModalRequest(request)) btns.forEach(b => { b.disabled = false; });
  }
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { pickAlbumVersion });
})(window.MLD = window.MLD || {});
