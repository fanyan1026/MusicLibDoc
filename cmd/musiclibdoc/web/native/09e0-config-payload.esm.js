/* 原生 ES module 构建产物（源：web-src/09e0-config-payload.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09a0-tools-categories.esm.js";
import "./09a2b-cookie-rows.esm.js";
import "./09g2-settings-notify.esm.js";

/* 设置页表单 -> /api/config 请求体：只读取 DOM 与当前 S.config，不发请求。
 * 返回 {error} 表示不该继续保存（账号密码类改动需走专属按钮）。
 * @export pages.settings: configSaveBody
 * @import dom: $
 * @import i18n: tr
 * @import services: cookieRows, ensureCookieRows
 * @import settings: notifyFormBody
 * @import tools: orgCategoryTablePayload, orgRegionsPayload
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { tr } = MLD.i18n;import { $ } from "./01-core.esm.js";
import { orgCategoryTablePayload, orgRegionsPayload } from "./09a0-tools-categories.esm.js";
import { notifyFormBody } from "./09g2-settings-notify.esm.js";
import { cookieRows, ensureCookieRows } from "./09a2b-cookie-rows.esm.js";

const S = MLD.state;

export function configSaveBody() {
  // 统一兜底取值：浏览器缓存了旧 HTML、或某个控件被条件隐藏时，
  // $("#x").value 会抛 TypeError 让整次保存失败。
  const val = (id, def = "") => { const el = $("#" + id); return el && typeof el.value === "string" ? el.value : def; };
  const chk = (id, def = false) => { const el = $("#" + id); return el ? !!el.checked : def; };
  const num = (id, def, lo, hi) => {
    const n = Number(val(id).trim());
    if (!Number.isFinite(n)) return def;
    return Math.max(lo, Math.min(hi, n));
  };
  // 账号/密码有专属保存按钮（POST /api/password）。底部「保存设置」不提交
  // username/password，若用户在这里改了却提示成功，会造成“密码已改”的错觉。
  const accUser = $("#cfgUser"), accPwd = $("#cfgPwd"), accCur = $("#cfgPwdCur");
  const savedUser = (((S.config || {}).username) || "admin").trim();
  const accDirty = (accUser && accUser.value.trim() !== savedUser)
    || (accPwd && accPwd.value) || (accCur && accCur.value);
  if (accDirty) {
    return { error: tr("账号或密码有改动：请点上方「保存登录信息」单独保存；底部「保存设置」不会修改登录信息") };
  }
  // Cookie 输入框按注册表生成（09a2b），这里按行收集；空串表示「沿用已保存」。
  ensureCookieRows();
  const cookieDraft = cookieRows().map(({ key, suffix, label }) => ({ key, suffix, label, value: val("cfgCookie" + suffix).trim() }));
  const scoreText = val("cfgScore").trim();
  const score = scoreText === "" ? 65 : Number(scoreText);
  const body = {
    music_dirs: val("cfgDirs").split("\n").map(s => s.trim()).filter(Boolean),
    min_match_score: Number.isFinite(score) ? score : 65,
    existing_compare: val("cfgExisting", "auto"),
    exclude_dirs: val("cfgExclude").split(",").map(s => s.trim()).filter(Boolean),
    artist_aliases: val("cfgArtistAliases").split("\n").map(s => s.trim()).filter(Boolean),
    artist_alias_seed: chk("cfgArtistSeed", true),
    providers: { lrclib: chk("cfgLrclib"), netease: chk("cfgNetease"), qq: chk("cfgQq"), kuwo: chk("cfgKuwo"), kugou: chk("cfgKugou") },
    lrclib: { contact: val("cfgLrclibContact").trim(), app_id: ((S.config || {}).lrclib || {}).app_id || "" },
    cookies: Object.fromEntries(cookieDraft.map(c => [c.key, c.value])),
    net: { proxy: val("cfgProxy").trim(), prefer_ipv4: chk("cfgIpv4") },
    trusted_proxies: val("cfgTrustedProxies").split("\n").map(s => s.trim()).filter(Boolean),
    gateway_admins: val("cfgGatewayAdmins").split("\n").map(s => s.trim()).filter(Boolean),
    rename_audio_with_lrc: chk("cfgRenameAudio"),
    tag_write: chk("cfgTagWrite"),
    verify_skip_instrumental: chk("cfgVerifySkipInstr", true),
    skip_hidden: chk("cfgSkipHidden"),
    scan_workers: num("cfgScanWorkers", 4, 1, 8),
    write_instrumental_lrc: chk("cfgWriteInstLrc"),
    auto_scrape: {
      enabled: chk("cfgAutoEnabled"),
      max_batch: num("cfgAutoBatch", 200, 1, 1000),
      last_run: ((S.config || {}).auto_scrape || {}).last_run || 0,
      last_status: ((S.config || {}).auto_scrape || {}).last_status || "",
      last_summary: ((S.config || {}).auto_scrape || {}).last_summary || "",
    },
    watch: {
      enabled: chk("cfgWatchEnabled"),
      debounce_seconds: num("cfgWatchDebounce", 30, 1, 3600),
    },
    // 自动整理（P1 只读预览）：一起保存，避免用户改完模板忘了保存。
    organize: {
      inbox: $("#cfgOrgInbox") ? $("#cfgOrgInbox").value.trim() : "",
      root: $("#cfgOrgRoot") ? $("#cfgOrgRoot").value.trim() : "",
      template: $("#cfgOrgTemplate") ? $("#cfgOrgTemplate").value.trim() : "",
      overwrite: $("#cfgOrgOverwrite") ? $("#cfgOrgOverwrite").value : "quality",
      delete_source: $("#cfgOrgDeleteSource") ? $("#cfgOrgDeleteSource").checked : true,
      reuse_album_dir: $("#cfgOrgReuseAlbum") ? $("#cfgOrgReuseAlbum").checked : true,
      auto_ingest: $("#cfgOrgAutoIngest") ? $("#cfgOrgAutoIngest").checked : false,
      verify_integrity: $("#cfgOrgVerifyIntegrity") ? $("#cfgOrgVerifyIntegrity").checked : true,
      ffmpeg_path: $("#cfgOrgFfmpegPath") ? $("#cfgOrgFfmpegPath").value.trim() : "",
      auto_ingest_delay: (() => {
        const n = Number($("#cfgOrgAutoDelay") ? $("#cfgOrgAutoDelay").value : 120);
        return Number.isFinite(n) ? Math.min(3600, Math.max(30, n)) : 120;
      })(),
      // 分类规则与地区类别表一起保存：表格里的类别名会补进分类规则，
      // 「库里文件夹叫什么」「哪些国家码算这一类」都从表里取。
      categories: orgCategoryTablePayload().categories,
      regions: orgRegionsPayload(),
    },
    notify: notifyFormBody(),
  };
  return { body, newCookies: cookieDraft.filter(c => c.value) };
}





/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.pages = MLD.pages || {};
MLD.pages.settings = MLD.pages.settings || {};
Object.assign(MLD.pages.settings, { configSaveBody });
