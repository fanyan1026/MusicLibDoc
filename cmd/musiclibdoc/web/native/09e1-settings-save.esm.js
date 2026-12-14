/* 原生 ES module 构建产物（源：web-src/09e1-settings-save.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./01b-platforms.esm.js";
import "./09a2-drawer.esm.js";
import "./09a2b-cookie-rows.esm.js";
import "./09a2c-services-cookie.esm.js";
import "./09e0-config-payload.esm.js";
import "./09g2-settings-notify.esm.js";

/* 设置保存与全自动整理弹窗：从 10-init.js 拆出的第一个页面模块。
 * 只暴露 MLD.pages.settings，内部仍复用现有全局 API；旧调用点通过别名逐步迁移。
 * @export pages.settings: saveConfig
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr

 * @import pages.settings: configSaveBody
 * @import platforms: platLabel
 * @import services: cookieRows, renderCookieSaved
 * @import settings: validateNotifyConfig
 * @import tools: closeDrawer
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { closeDrawer } from "./09a2-drawer.esm.js";
import { renderCookieSaved } from "./09a2c-services-cookie.esm.js";
import { cookieRows } from "./09a2b-cookie-rows.esm.js";
import { platLabel } from "./01b-platforms.esm.js";
import { configSaveBody } from "./09e0-config-payload.esm.js";
import { validateNotifyConfig } from "./09g2-settings-notify.esm.js";

const S = MLD.state;

export async function saveConfig() {
  if (S.configLoadFailed) {
    toast(tr("设置没有加载成功，已阻止保存以免覆盖现有配置，请关闭后重试"), "err");
    return;
  }
  const btn = $("#cfgSave");
  if (btn) { btn.disabled = true; btn.textContent = tr("保存中…"); }
  try {
  // 表单 -> 请求体的收集在 09e0 里（已排在本段之前，可以直接取）。
  const built = configSaveBody();
  if (built.error) {
    toast(built.error, "err");
    return;
  }
  const { body, newCookies } = built;
  // 目录体检结果只受「目录集合」影响，顺序变化不算变化：和后端
  // SameDirProbeInputs 一样先 trim、去空、排序再比较，避免拖动排序就误报作废。
  const sortedDirs = (list) => (Array.isArray(list) ? list : [])
    .map(s => String(s || "").trim()).filter(Boolean).sort();
  // 必须在保存/回读之前快照旧配置：回读会把 S.config 换成本次保存后的值，
  // 那时再比较两边永远相等，提示就不会出现。
  const prevMusicDirs = JSON.stringify(sortedDirs((S.config || {}).music_dirs));
  const prevExcludeDirs = JSON.stringify(sortedDirs((S.config || {}).exclude_dirs));
  // 启用通知但必填项为空/格式不对时不要提交：后端只在发送时告警，
  // 保存“成功”会让用户误以为通知已经可用。
  const notifyErr = validateNotifyConfig(body.notify);
  if (notifyErr) {
    toast(notifyErr, "err");
    return;
  }
  let saveResp = null;
  try {
    saveResp = await api("/api/config", { method: "POST", body: JSON.stringify(body) });
  } catch (e) {
    // 提交阶段失败：配置一定没写进去，可以让用户改完重试。
    toast(tr("保存失败：{error}", { error: e.message || tr("请检查填写内容") }), "err");
    return;
  }
  // 非致命告警：配置已保存，但新增的音乐目录当前不可写（server 端 warnings）。
  const saveWarns = (saveResp && Array.isArray(saveResp.warnings)) ? saveResp.warnings : [];
  // 回读失败是另一回事：配置已经写入，再提示「保存失败」会让用户重复提交。
  let readbackErr = null;
  try { S.config = await api("/api/config"); } catch (e) { readbackErr = e; }
  // Cookie 明文不回显：主动清空输入框并刷新「已保存」标签，避免下次
  // 打开设置看到空框误以为没保存。
  cookieRows().forEach(({ suffix }) => { const box = $("#cfgCookie" + suffix); if (box) box.value = ""; });
  renderCookieSaved();
  const savedCookies = newCookies.map(c => platLabel(c.label));
  closeDrawer();
  // 音乐目录/排除目录变了，后端正在后台重探：抽屉已关，给一句提示，
  // 用户重新打开设置就能看到新目录的自检结果。
  const dirsChanged = JSON.stringify(sortedDirs(body.music_dirs)) !== prevMusicDirs
    || JSON.stringify(sortedDirs(body.exclude_dirs)) !== prevExcludeDirs;
  const baseMsg = savedCookies.length
    ? tr("{names} Cookie 已保存并生效（出于安全不回显明文，输入框保持空白）", { names: savedCookies.join(", ") })
    : tr("设置已保存");
  // 目录体检不再自动触发；配置变更后旧结果已作废，提示用户手动体检。
  const dirMsg = dirsChanged ? tr("；音乐目录/排除目录已变化，旧体检结果已作废，需要时在设置页点「全库体检」") : "";
  const warnMsg = saveWarns.length
    ? tr("；目录权限检查未通过：{first}{more}", {
        first: saveWarns[0],
        more: saveWarns.length > 1 ? tr("（另有 {n} 个目录）", { n: saveWarns.length - 1 }) : "",
      })
    : "";
  toast(baseMsg + dirMsg + warnMsg
    + (readbackErr ? tr("；注意：设置已写入，但回读失败，请刷新页面确认") : ""),
  (readbackErr || saveWarns.length) ? "warn" : "ok");
  } catch (e) {
    toast(tr("保存失败：{error}", { error: e.message || tr("请检查填写内容") }), "err");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("保存设置"); }
  }
}



/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { saveConfig });
