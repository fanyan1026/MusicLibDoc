/*
 * @export actions: unmatchAlbum
 * @import core: api, esc, toast
 * @import i18n: tr
 * @import library: loadLibrary
 * @import main: renderMain
 * @import ui: confirmDo
 */
(function (MLD) {
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;
/* 取消专辑平台匹配：确认、提交与局部刷新 */
// 取消专辑的平台匹配：只清匹配元数据，不动音频标签/歌词/扫描分组。
// 若这张卡是同平台合并出来的，把被合并的 album_id 一起清掉，否则其中一张
// 仍留着旧匹配，重新打开又会合回来。
async function unmatchAlbum(al) {
  if (!al) return;
  const ids = [al.id].concat((al.merged_ids || []).map(String).filter(Boolean));
  MLD.ui.confirmDo(tr("取消匹配"), tr("确定取消「{name}」的平台匹配吗？<br>只清除平台映射，恢复为未匹配状态；<b>不会</b>改动音频标签、歌词或已写入的封面，之后可重新选版本。", { name: esc(al.name || "") }), tr("取消匹配"), async () => {
    try {
      await api("/api/album/unmatch", { method: "POST", body: JSON.stringify({ ids }) });
    } catch (e) {
      return toast(tr("取消匹配失败：{error}", { error: e.message }), "err");
    }
    toast(tr("已取消匹配"));
    try {
      await MLD.library.loadLibrary();
      MLD.main.renderMain();
    } catch (e) {
      toast(tr("已取消匹配，但刷新列表失败，请刷新页面查看"), "warn");
    }
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { unmatchAlbum });
})(window.MLD = window.MLD || {});
