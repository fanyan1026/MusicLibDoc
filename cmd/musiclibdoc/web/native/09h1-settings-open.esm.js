/* 原生 ES module 构建产物（源：web-src/09h1-settings-open.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a-tools.esm.js";
import "./09a0-tools-categories.esm.js";
import "./09a2-drawer.esm.js";
import "./09a2-services.esm.js";
import "./09a2b-cookie-rows.esm.js";
import "./09a2c-services-cookie.esm.js";
import "./09a2d-services-cookie-check.esm.js";
import "./09d1-regions-view.esm.js";
import "./09g1-settings-autoscrape.esm.js";
import "./09g2-settings-notify.esm.js";
import "./09h-settings-drawer.esm.js";

/*
 * @import cmd: on
 * @export settings: loadCatDirCandidates, openDrawer
 * @import core: api, toast
 * @import dom: $
 * @import i18n: tr
 * @import regions: loadRegions
 * @import services: cookieRows, ensureCookieRows, invalidateCookieState, loadSourceHealth, renderCookieSaved
 * @import settings: loadAutoScrapeState, setDrawerTab, setWecomHookSaved
 * @import tools: escapeAttr, fillOrgForm, setDrawerOpen
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $, api, toast } from "./01-core.esm.js";
import { fillOrgForm } from "./09a-tools.esm.js";
import { escapeAttr } from "./09a0-tools-categories.esm.js";
import { setDrawerOpen } from "./09a2-drawer.esm.js";
import { loadSourceHealth } from "./09a2-services.esm.js";
import { renderCookieSaved } from "./09a2c-services-cookie.esm.js";
import { invalidateCookieState } from "./09a2d-services-cookie-check.esm.js";
import { cookieRows, ensureCookieRows } from "./09a2b-cookie-rows.esm.js";
import { loadRegions } from "./09d1-regions-view.esm.js";
import { loadAutoScrapeState } from "./09g1-settings-autoscrape.esm.js";
import { setWecomHookSaved } from "./09g2-settings-notify.esm.js";
import { setDrawerTab } from "./09h-settings-drawer.esm.js";

const S = MLD.state;
// 页签切换在辅助分段里先加载。

export async function openDrawer(tab) {
  // 安装脚本写入的音乐库路径在后端 config.json 里，打开设置时重新拉一次，保证直接带出而不是空框。
  // 拉取失败时绝不能按"空配置"回填：一旦保存就把 music_dirs 等写成空数组，等于清空用户配置。
  S.configLoadFailed = false;
  try { S.config = await api("/api/config"); } catch (e) {
    S.configLoadFailed = true;
    toast(tr("读取设置失败，本次不提供保存：{error}", { error: e.message }), "err");
  }
  const cfgSaveBtn = $("#cfgSave");
  if (cfgSaveBtn) {
    cfgSaveBtn.disabled = !!S.configLoadFailed;
    cfgSaveBtn.title = S.configLoadFailed ? tr("读取设置失败，请关闭后重试") : "";
  }
  const c = S.config;
  $("#cfgDirs").value = (c.music_dirs || []).join("\n");
  $("#cfgScore").value = c.min_match_score != null ? c.min_match_score : 65;
  $("#cfgExisting").value = c.existing_compare || "auto";
  $("#cfgExclude").value = (c.exclude_dirs || []).join(",");
  $("#cfgArtistAliases").value = (c.artist_aliases || []).join("\n");
  $("#cfgArtistSeed").checked = c.artist_alias_seed !== false;
  fillOrgForm(c);
  // 打开设置时顺手拉一次地区缓存，别让面板一直空着。
  loadRegions(false);
  const p = c.providers || {};
  $("#cfgLrclib").checked = !!p.lrclib;
  $("#cfgNetease").checked = !!p.netease;
  $("#cfgQq").checked = !!p.qq;
  // 酷我是「缺键即关」的新平台：老配置里没有这个键，勾选框就是未勾。
  if ($("#cfgKuwo")) $("#cfgKuwo").checked = !!p.kuwo;
  if ($("#cfgKugou")) $("#cfgKugou").checked = !!p.kugou;
  $("#cfgLrclibContact").value = (c.lrclib || {}).contact || "";
  // Cookie 是只写字段：GET 不回显明文，输入框始终留空；用显眼的标签展示保存状态，
  // 避免用户看到空框误以为「保存了又没了」。
  ensureCookieRows();
  cookieRows().forEach(({ suffix }) => {
    const box = $("#cfgCookie" + suffix);
    if (box) box.value = "";
    invalidateCookieState(suffix);
  });
  renderCookieSaved();
  $("#cfgProxy").value = (c.net || {}).proxy || "";
  $("#cfgIpv4").checked = (c.net || {}).prefer_ipv4 !== false;
  $("#cfgTrustedProxies").value = (c.trusted_proxies || []).join("\n");
  $("#cfgGatewayAdmins").value = (c.gateway_admins || []).join("\n");
  $("#cfgRenameAudio").checked = !!c.rename_audio_with_lrc;
  $("#cfgTagWrite").checked = !!c.tag_write;
  $("#cfgVerifySkipInstr").checked = c.verify_skip_instrumental !== false;
  // 这三项默认是 true，用 !==false 兼容缺少字段的老配置。
  $("#cfgSkipHidden").checked = c.skip_hidden !== false;
  $("#cfgScanWorkers").value = c.scan_workers || 4;
  $("#cfgWriteInstLrc").checked = c.write_instrumental_lrc !== false;
  const a = c.auto_scrape || {};
  $("#cfgAutoEnabled").checked = !!a.enabled;
  $("#cfgAutoBatch").value = a.max_batch || 200;
  const wf = c.watch || {};
  $("#cfgWatchEnabled").checked = wf.enabled !== false;
  $("#cfgWatchDebounce").value = wf.debounce_seconds || 30;
  const n = c.notify || {};
  $("#cfgNotifyEmail").checked = !!n.email_enabled;
  $("#cfgMailHost").value = n.email_host || "";
  $("#cfgMailPort").value = n.email_port || 465;
  $("#cfgMailTls").value = n.email_tls === false ? "0" : "1";
  $("#cfgMailUser").value = n.email_user || "";
  $("#cfgMailPass").value = "";
  $("#cfgMailPass").placeholder = n.email_pass_set ? tr("已保存授权码，留空保持不变") : tr("留空则保持原密码");
  $("#cfgMailFrom").value = n.email_from || "";
  $("#cfgMailTo").value = n.email_to || "";
  $("#cfgNotifyWecom").checked = !!n.wecom_enabled;
  $("#cfgWecomHook").value = "";
  setWecomHookSaved(!!n.wecom_webhook_set);
  $("#cfgWecomHook").placeholder = n.wecom_webhook_set ? tr("已保存 Webhook，留空保持不变；填新值可覆盖") : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...";
  $("#cfgNotifyDownload").checked = n.on_download !== false;
  $("#cfgNotifyAuto").checked = n.on_auto !== false;
  $("#cfgNotifyError").checked = n.on_error !== false;
  $("#cfgNotifyIngest").checked = !!n.on_ingest;
  $("#cfgUser").value = c.username || "admin";
  $("#cfgPwd").value = "";
  $("#cfgPwdCur").value = "";
  $("#cfgListenPort").value = c.listen_port || 8899;
  setDrawerTab(tab || "library");
  setDrawerOpen(true);
  loadSourceHealth(false);
  loadAutoScrapeState();
}

// 自动整理配置回填：设置抽屉与待整理工作台共用同一份表单。
// 库根下第一层文件夹名，给「地区类别表」的文件夹名一列当候选：
// 用户库里可能叫「1」「中文」这种看不出地区的名字，只能由他来指定。
let catDirCandidates = null;

export async function loadCatDirCandidates(force) {
  const list = $("#orgCatDirList");
  if (!list) return;
  if (!catDirCandidates || force) {
    try {
      const d = await api("/api/library/top-dirs");
      catDirCandidates = (d && d.names) || [];
    } catch (e) {
      catDirCandidates = [];
      return;
    }
  }
  list.innerHTML = catDirCandidates
    .map(n => `<option value="${escapeAttr(n)}"></option>`)
    .join("");
}

/* 打开设置抽屉：回填配置、Cookie 状态与通知字段。 */

MLD.cmd.on("settings.loadCatDirCandidates", loadCatDirCandidates);






/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { loadCatDirCandidates, openDrawer });
