/* 最近入库队列的纯数据 helper：条目查找、草稿脏判定、标题、专辑分组与侧边标签。
 * 只读 S.intakeQueue 与右侧表单，不发请求；加载早于 09c，供加载/渲染各段共用。
 * @export intake: intakeAlbumItems, intakeAlbumKey, intakeAlbumName, intakeDraftDirty, intakeItemById, intakeSideTag, intakeTitleOf
 * @import dom: $
 * @import i18n: tr
 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { tr } = MLD.i18n;

function intakeItemById(id) {
  return (S.intakeQueue || []).find(x => x.id === id);
}

// 最近入库右侧的路径输入框是否已被用户改过；后台刷新时用它决定是否跳过重绘。
function intakeDraftDirty() {
  if (S.toolPage !== "intake") return false;
  const input = $("#intakeDst");
  const it = intakeItemById(S.intakeSel);
  if (!input || !it) return false;
  return input.value.trim() !== ((it.dst || "").trim());
}

function intakeTitleOf(it) {
  // 优先标签标题：刚落库还没扫到索引时 title 只是磁盘文件名，
  // 同专辑里两首同名文件就分不出谁是谁；有 tag_title 就用它。
  const raw = (it && (it.tag_title || it.title || it.dst)) || "";
  const tail = raw.replace(/\\/g, "/").split("/").pop() || raw;
  return tail.replace(/\.(flac|mp3|m4a|wav|ape|dsf|ogg|wma|aac)$/i, "");
}

// 同一次入库的专辑：目标路径的目录相同就视为同一张，批量确认/撤销按这个分组。
function intakeAlbumKey(it) {
  if (it && it.album_key) return it.album_key;
  const p = ((it && it.dst) || "").replace(/\\/g, "/");
  const cut = p.lastIndexOf("/");
  return cut > 0 ? p.slice(0, cut) : p;
}

function intakeAlbumName(it) {
  if (it && it.album) return it.album;
  const parts = intakeAlbumKey(it).split("/").filter(Boolean);
  return parts.pop() || tr("（单曲）");
}

function intakeAlbumItems(it) {
  const key = intakeAlbumKey(it);
  return (S.intakeQueue || []).filter(x => intakeAlbumKey(x) === key);
}

function intakeSideTag(it) {
  let tag;
  if (!it.in_library) tag = tr("待扫描");
  else if (it.track_status === "bad") tag = tr("有问题");
  else tag = it.lrc ? tr("有歌词") : tr("缺歌词");
  // 确认只表示“人看过了”，不能盖掉缺歌词/有问题这些还要处理的信息。
  return it.review === "ok" ? tr("已确认 · {tag}", { tag }) : tag;
}

MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, {
  intakeItemById, intakeDraftDirty, intakeTitleOf, intakeAlbumKey,
  intakeAlbumName, intakeAlbumItems, intakeSideTag,
});
})(window.MLD = window.MLD || {});
