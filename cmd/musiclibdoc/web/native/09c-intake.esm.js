/* 原生 ES module 构建产物（源：web-src/09c-intake.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./04b2-category-menu.esm.js";
import "./09c0-intake-model.esm.js";
import "./09c1-intake-render.esm.js";

/*
 * @export intake: ignoreIntake, loadIntakeQueue, revertIntake
 * @import cmd: on, run
 * @import core: api, esc, toast
 * @import dom: $
 * @import i18n: tr
 * @import intake: intakeItemById, renderIntakeList, renderIntakeScopeTabs
 * @import main: renderMenu
 * @import cmd: on, run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, esc, toast } from "./01-core.esm.js";
import { renderMenu } from "./04b2-category-menu.esm.js";
import { renderIntakeList, renderIntakeScopeTabs } from "./09c1-intake-render.esm.js";

const S = MLD.state;
/* ---------------- 最近入库 ---------------- */
// 条目查找、标题、专辑分组等纯数据 helper 在 09c0（加载早于本段），直接用 MLD.intake.*。
const intakeItemById = (...a) => MLD.intake.intakeItemById(...a);

export async function ignoreIntake(id) {
  if (!window.confirm(tr("把这条记录标记为「已忽略」？文件不会移动，只是不再出现在待处理/整理独占里。"))) return;
  try {
    await api("/api/intake/forget", { method: "POST", body: JSON.stringify({ id }) });
    loadIntakeQueue();
  } catch (e) {
    if (!intakeError(e, tr("忽略失败"))) alert(e.message || tr("忽略失败"));
  }
}

export async function revertIntake(id) {
  if (!window.confirm(tr("把这首歌从音乐库搬回原来的位置？新建的空目录会一起清掉。"))) return;
  try {
    await api("/api/intake/revert", { method: "POST", body: JSON.stringify({ id }) });
    await MLD.cmd.run("settings.refreshData");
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

export async function loadIntakeQueue(more = false) {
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
      renderIntakeList();
      MLD.cmd.run("intake.renderIntakeDetail");
      renderIntakeScopeTabs();
    }
    renderMenu();
  } catch (e) {
    if (seq !== intakeQueueSeq) return;
    // 分页失败不能把已经加载的几百条清空：保留原列表，只提示这次没取到更早的。
    if (more) {
      toast(tr("加载更早失败：{why}", { why: (e.message || tr("未知错误")) }), "err");
      if (S.toolPage === "intake") renderIntakeList();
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
    if (onPage) renderIntakeScopeTabs();
    renderMenu();
  }
}

/* 最近入库队列：加载、分页与条目查找；字段 helper 见 09c0。 */

MLD.cmd.on("intake.ignoreIntake", ignoreIntake);
MLD.cmd.on("intake.revertIntake", revertIntake);
// 被 8 个段调用（设置页刷新、整理完成、CUE、复核标记、事件按钮），
// 直接引用会把它们全绑进 09c 的环；登记成命令，调用方只依赖 MLD.cmd。
MLD.cmd.on("intake.loadQueue", loadIntakeQueue);

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.intake = MLD.intake || {};
Object.assign(MLD.intake, { ignoreIntake, loadIntakeQueue, revertIntake });
