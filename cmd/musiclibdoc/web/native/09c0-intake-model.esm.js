/* 原生 ES module 构建产物（源：web-src/09c0-intake-model.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/* 最近入库队列的纯数据 helper：条目查找、草稿脏判定、标题、专辑分组与侧边标签。
 * 只读 S.intakeQueue 与右侧表单，不发请求；加载早于 09c，供加载/渲染各段共用。
 * @export intake: intakeAlbumItems, intakeAlbumKey, intakeAlbumName, intakeDraftDirty, intakeItemById, intakeSideTag, intakeTitleOf
 * @import dom: $
 * @import i18n: tr, trId
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
const { tr, trId } = MLD.i18n;const S = MLD.state;

export function intakeItemById(id) {
  return (S.intakeQueue || []).find(x => x.id === id);
}

// 最近入库右侧的路径输入框是否已被用户改过；后台刷新时用它决定是否跳过重绘。
export function intakeDraftDirty() {
  if (S.toolPage !== "intake") return false;
  const input = $("#intakeDst");
  const it = intakeItemById(S.intakeSel);
  if (!input || !it) return false;
  return input.value.trim() !== ((it.dst || "").trim());
}

export function intakeTitleOf(it) {
  // 优先标签标题：刚落库还没扫到索引时 title 只是磁盘文件名，
  // 同专辑里两首同名文件就分不出谁是谁；有 tag_title 就用它。
  const raw = (it && (it.tag_title || it.title || it.dst)) || "";
  const tail = raw.replace(/\\/g, "/").split("/").pop() || raw;
  return tail.replace(/\.(flac|mp3|m4a|wav|ape|dsf|ogg|wma|aac)$/i, "");
}

// 同一次入库的专辑：目标路径的目录相同就视为同一张，批量确认/撤销按这个分组。
export function intakeAlbumKey(it) {
  if (it && it.album_key) return it.album_key;
  const p = ((it && it.dst) || "").replace(/\\/g, "/");
  const cut = p.lastIndexOf("/");
  return cut > 0 ? p.slice(0, cut) : p;
}

export function intakeAlbumName(it) {
  if (it && it.album) return it.album;
  const parts = intakeAlbumKey(it).split("/").filter(Boolean);
  return parts.pop() || tr("（单曲）");
}

export function intakeAlbumItems(it) {
  const key = intakeAlbumKey(it);
  return (S.intakeQueue || []).filter(x => intakeAlbumKey(x) === key);
}

export function intakeSideTag(it) {
  let tag;
  // 索引里还有记录、文件却已经不在了（手删/被移走）：这不是「待扫描」，
  // 等扫描只会等来一条移除记录，得直说文件已不在库。
  if (it.file_missing) tag = trId("ui.intake.file_missing", "文件已不在库");
  else if (!it.in_library) tag = tr("待扫描");
  else if (it.track_status === "bad") tag = tr("有问题");
  else tag = it.lrc ? tr("有歌词") : tr("缺歌词");
  // 确认只表示“人看过了”，不能盖掉缺歌词/有问题这些还要处理的信息。
  return it.review === "ok" ? tr("已确认 · {tag}", { tag }) : tag;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { intakeAlbumItems, intakeAlbumKey, intakeAlbumName, intakeDraftDirty, intakeItemById, intakeSideTag, intakeTitleOf });
