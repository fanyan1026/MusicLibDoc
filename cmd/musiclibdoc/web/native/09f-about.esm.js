/* 原生 ES module 构建产物（源：web-src/09f-about.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/* 关于面板、版本检查与运行时长：从 10-init.js 拆出的独立模块。
 * 只暴露 MLD.about，内部格式化函数不再泄漏到全局。
 * @export about: checkUpdateNow, loadVersion
 * @import dom: $
 * @import i18n: tr
 * @import net: apiUrl
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
const { tr } = MLD.i18n;export async function loadVersion() {
  try {
    const r = await fetch(MLD.net.apiUrl("/api/health"), { cache: "no-store" });
    const j = await r.json();
    if (j && j.version) {
      $("#verBadge").textContent = "v" + j.version + (j.platform === "go" ? " · Go" : "");
      $("#aboutVer").textContent = "v" + j.version;
      $("#aboutCurrent").textContent = "v" + j.version;
      $("#aboutPlatform").textContent = j.platform === "go" ? tr("Go 静态二进制") : (j.platform || "—");
      $("#aboutUptime").textContent = formatUptime(j.uptime || 0);
    }
    // uptime 只在「关于」面板真正打开、且页面前台时刷新，5 秒一次。
    // 旧实现是无条件每秒打一次 /api/health：页面挂着不动，后端就要一直读
    // config.json、在机械盘上反复唤醒数据盘，对 NAS 休眠影响很大。
    setInterval(async () => {
      if (document.hidden) return;
      const panel = document.querySelector('.drawer-panel[data-dpanel="about"]');
      if (!panel || !panel.offsetParent) return;
      try {
        const r = await fetch(MLD.net.apiUrl("/api/health"), { cache: "no-store" });
        const j = await r.json();
        if (j && typeof j.uptime === "number") {
          $("#aboutUptime").textContent = formatUptime(j.uptime);
        }
      } catch (_) {}
    }, 5000);
  } catch (e) { /* 版本号取不到不影响使用 */ }
  // 更新提示：顶部 verBadge 旁胶囊 + 关于面板完整展示。
  try {
    const r = await fetch(MLD.net.apiUrl("/api/update"), { method: "POST" });
    const j = await r.json();
    if (j) updateAboutPanel(j);
  } catch (e) { /* GitHub 访问不到时静默，不打扰用户 */ }
}

// formatUptime 秒 → 人类可读 "3 天 4 小时 / 12 分钟 / 45 秒"
function formatUptime(sec) {
  if (sec < 60) return tr("{n} 秒", { n: sec });
  if (sec < 3600) return tr("{m} 分钟 {s} 秒", { m: Math.floor(sec/60), s: sec%60 });
  if (sec < 86400) {
    const h = Math.floor(sec/3600), m = Math.floor((sec%3600)/60);
    return tr("{h} 小时 {m} 分钟", { h: h, m: m });
  }
  const d = Math.floor(sec/86400), h = Math.floor((sec%86400)/3600);
  return tr("{d} 天 {h} 小时", { d: d, h: h });
}

// updateAboutPanel 把更新检查结果渲染到关于面板 + 顶部胶囊
// 永远显示当前版本号，避免空字符串或占位符
function updateAboutPanel(j) {
  const status = $("#aboutUpdateStatus");
  const card = $("#aboutUpdateCard");
  const tag = $("#aboutUpdateTag");
  const urlA = $("#aboutUpdateUrl");
  const note = $("#aboutUpdateNote");
  const cur = j && j.current ? j.current : ($("#aboutCurrent").textContent || "").replace(/^v/, "");

  // 先兜底写当前版本，防止 j 为空时 tag 里还是占位符
  if (cur && tag && !tag.dataset.updated) {
    tag.textContent = "v" + cur;
    tag.dataset.updated = "current";
  }

  if (!j || !j.latest) {
    // GitHub 不可达或缓存过期：隐藏卡片，状态说清楚
    if (status) {
      const hint = j ? tr("暂时无法访问 GitHub，稍后再试") : tr("版本号信息未就绪");
      status.textContent = hint;
      status.classList.add("muted");
    }
    if (card) card.classList.add("hidden");
    return;
  }
  if (j.has_update) {
    // 有新版本：显示新版本号 + Release Notes + 顶部胶囊
    if (status) {
      status.textContent = tr("发现新版本 v{latest}（当前 v{current}）", { latest: j.latest, current: j.current });
      status.classList.remove("muted");
      status.style.color = "var(--brand)";
    }
    if (card) {
      card.classList.remove("hidden");
      if (tag) { tag.textContent = "v" + j.latest; tag.dataset.updated = "latest"; }
      if (urlA) urlA.href = j.url || "https://github.com/fanyan1026/MusicLibDoc/releases/latest";
      if (note) note.textContent = j.note || "";
    }
    const ver = $("#verBadge");
    if (ver && !document.querySelector(".update-hint")) {
      const hint = document.createElement("a");
      hint.href = j.url || "https://github.com/fanyan1026/MusicLibDoc/releases/latest";
      hint.target = "_blank"; hint.rel = "noopener";
      hint.className = "update-hint";
      hint.textContent = tr("有更新 v{version}", { version: j.latest });
      hint.title = j.note || tr("点击查看 Release Notes");
      ver.parentElement.appendChild(hint);
    }
  } else {
    // 已是最新：卡片隐藏，tag 回归当前版本
    if (status) {
      status.textContent = tr("已是最新版本（v{version}）", { version: j.current });
      status.classList.add("muted");
      status.style.color = "";
    }
    if (card) card.classList.add("hidden");
    if (tag && tag.dataset.updated === "latest") {
      tag.textContent = "v" + cur;
      tag.dataset.updated = "current";
    }
  }
}

// 手动检查更新（强制刷新缓存）
export async function checkUpdateNow() {
  const btn = $("#btnCheckUpdate");
  const status = $("#aboutUpdateStatus");
  const card = $("#aboutUpdateCard");
  if (btn) { btn.disabled = true; btn.textContent = tr("检查中…"); }
  if (status) { status.textContent = tr("正在从 GitHub 拉取…"); status.style.color = ""; status.classList.remove("muted"); }
  try {
    const r = await fetch(MLD.net.apiUrl("/api/update?force=1"), { method: "POST" });
    const j = await r.json();
    updateAboutPanel(j);
  } catch (e) {
    if (status) { status.textContent = tr("检查失败：网络问题或 GitHub 不可达"); status.classList.add("muted"); }
    if (card) card.classList.add("hidden");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("立即检查更新"); }
  }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.about = MLD.about || {};
Object.assign(MLD.about, { checkUpdateNow, loadVersion });
