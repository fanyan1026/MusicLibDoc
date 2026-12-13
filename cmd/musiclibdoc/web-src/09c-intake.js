(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;
/* ---------------- 最近入库 ---------------- */
async function ignoreIntake(id) {
  if (!window.confirm(tr("把这条记录标记为「已忽略」？文件不会移动，只是不再出现在待处理/整理独占里。"))) return;
  try {
    await api("/api/intake/forget", { method: "POST", body: JSON.stringify({ id }) });
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("忽略失败"))) alert(e.message || tr("忽略失败"));
  }
}

async function revertIntake(id) {
  if (!window.confirm(tr("把这首歌从音乐库搬回原来的位置？新建的空目录会一起清掉。"))) return;
  try {
    await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id }) });
    await MLD.settings.refreshData();
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("撤销失败"))) alert(e.message || tr("撤销失败"));
  }
}

// 工作台打开时把错误写进右侧结果行；设置抽屉里没有这一行，才回退到 alert。
function intakeError(e, fallback) {
  const res = $("#intakeRes");
  if (!res) return false;
  res.style.color = "#c0392b";
  res.textContent = (e && e.message) || fallback;
  return true;
}

/* ---------------- 最近入库工作台 ----------------
 * 设置抽屉里的「最近入库」是入库流水（全量、含手动与已撤销）；这里是待办队列：
 * 只列「自动整理刚放进库、还没被确认」的曲目。左边一条一条列，右边是这条的
 * 目标路径、标签与处理按钮。确认过的不再出现，没确认的会一直留着。
 */
let intakeQueueSeq = 0;
const INTAKE_PAGE_SIZE = 200;

async function loadIntakeQueue(more = false) {
  const seq = ++intakeQueueSeq;
  const onPage = S.toolPage === "intake";
  const scope = S.intakeScope === "confirmed" ? "confirmed" : "queue";
  const offset = onPage && more ? Number(S.intakeOffset || 0) : 0;
  try {
    // 页面上按 200 条分页；整张操作会在点击时单独取完整专辑，避免页边界
    // 只处理半张专辑。不在页面时只取 1 条，主要为了拿计数。
    const limit = onPage ? String(INTAKE_PAGE_SIZE) : "1";
    const d = await api(`/api/intake/recent?scope=${scope}&limit=${limit}&offset=${offset}`);
    if (seq !== intakeQueueSeq) return;
    S.intakeCount = Number(d.queue || 0);
    S.intakeConfirmedCount = Number(d.confirmed || 0);
    if (onPage) {
      const items = d.items || [];
      S.intakeQueue = more ? (S.intakeQueue || []).concat(items) : items;
      S.intakeOffset = offset + items.length;
      S.intakeHasMore = !!d.has_more;
      S.intakeTotal = Number(d.total || 0);
      // 选中的那条被标记/撤销后从队列消失，自动落到第一条，别让右侧停在空气上。
      if (!intakeItemById(S.intakeSel)) S.intakeSel = (S.intakeQueue[0] || {}).id || null;
      MLD.intake.renderIntakeList();
      MLD.intake.renderIntakeDetail();
      MLD.intake.renderIntakeScopeTabs();
    }
    MLD.main.renderMenu();
  } catch (e) {
    if (seq !== intakeQueueSeq) return;
    // 分页失败不能把已经加载的几百条清空：保留原列表，只提示这次没取到更早的。
    if (more) {
      toast(tr("加载更早失败：{why}", { why: (e.message || tr("未知错误")) }), "err");
      if (S.toolPage === "intake") MLD.intake.renderIntakeList();
      return;
    }
    S.intakeQueue = null;
    S.intakeCount = 0;
    S.intakeConfirmedCount = 0;
    S.intakeOffset = 0;
    S.intakeHasMore = false;
    S.intakeTotal = 0;
    const box = $("#toolTree");
    if (S.toolPage === "intake" && box) {
      box.innerHTML = `<div class="empty">${tr("读取失败：{why}", { why: esc(e.message || tr("未知错误")) })}</div>`;
    }
    if (onPage) MLD.intake.renderIntakeScopeTabs();
    MLD.main.renderMenu();
  }
}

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

/* 最近入库队列：加载、分页、条目查找与字段 helper。 */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, {
  ignoreIntake, revertIntake, loadIntakeQueue,
  intakeItemById, intakeDraftDirty, intakeTitleOf, intakeAlbumKey,
  intakeAlbumName, intakeAlbumItems, intakeSideTag,
});
})(window.MLD = window.MLD || {});
