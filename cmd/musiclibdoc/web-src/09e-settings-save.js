/* 设置保存与全自动整理弹窗：从 10-init.js 拆出的第一个页面模块。
 * 只暴露 MLD.pages.settings，内部仍复用现有全局 API；旧调用点通过别名逐步迁移。 */
(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr } = MLD.i18n;

async function saveConfig() {
  if (S.configLoadFailed) {
    toast(tr("设置没有加载成功，已阻止保存以免覆盖现有配置，请关闭后重试"), "err");
    return;
  }
  const btn = $("#cfgSave");
  if (btn) { btn.disabled = true; btn.textContent = tr("保存中…"); }
  try {
  // 统一兜底取值：浏览器缓存了旧 HTML、或某个控件被条件隐藏时，
  // $("#x").value 会抛 TypeError 让整次保存失败（organize 段一直这么写，这里补齐）。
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
    toast(tr("账号或密码有改动：请点上方「保存登录信息」单独保存；底部「保存设置」不会修改登录信息"), "err");
    return;
  }
  const newNetCookie = val("cfgCookieNetease").trim();
  const newQqCookie = val("cfgCookieQq").trim();
  const scoreText = val("cfgScore").trim();
  const score = scoreText === "" ? 65 : Number(scoreText);
  const body = {
    music_dirs: val("cfgDirs").split("\n").map(s => s.trim()).filter(Boolean),
    min_match_score: Number.isFinite(score) ? score : 65,
    existing_compare: val("cfgExisting", "auto"),
    exclude_dirs: val("cfgExclude").split(",").map(s => s.trim()).filter(Boolean),
    artist_aliases: val("cfgArtistAliases").split("\n").map(s => s.trim()).filter(Boolean),
    artist_alias_seed: chk("cfgArtistSeed", true),
    providers: { lrclib: chk("cfgLrclib"), netease: chk("cfgNetease"), qq: chk("cfgQq") },
    lrclib: { contact: val("cfgLrclibContact").trim(), app_id: ((S.config || {}).lrclib || {}).app_id || "" },
    cookies: { netease: newNetCookie, qq: newQqCookie },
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
      categories: MLD.tools.orgCategoryTablePayload().categories,
      regions: MLD.tools.orgRegionsPayload(),
    },
    notify: MLD.settings.notifyFormBody(),
  };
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
  const notifyErr = MLD.settings.validateNotifyConfig(body.notify);
  if (notifyErr) {
    toast(notifyErr, "err");
    return;
  }
  let saveResp = null;
  try {
    saveResp = await MLD.net.api("/api/config", { method: "POST", body: JSON.stringify(body) });
  } catch (e) {
    // 提交阶段失败：配置一定没写进去，可以让用户改完重试。
    toast(tr("保存失败：{error}", { error: e.message || tr("请检查填写内容") }), "err");
    return;
  }
  // 非致命告警：配置已保存，但新增的音乐目录当前不可写（server 端 warnings）。
  const saveWarns = (saveResp && Array.isArray(saveResp.warnings)) ? saveResp.warnings : [];
  // 回读失败是另一回事：配置已经写入，再提示「保存失败」会让用户重复提交。
  let readbackErr = null;
  try { S.config = await MLD.net.api("/api/config"); } catch (e) { readbackErr = e; }
  // Cookie 明文不回显：主动清空输入框并刷新「已保存」标签，避免下次
  // 打开设置看到空框误以为没保存。
  const netBox = $("#cfgCookieNetease"); if (netBox) netBox.value = "";
  const qqBox = $("#cfgCookieQq"); if (qqBox) qqBox.value = "";
  MLD.services.renderCookieSaved();
  const savedCookies = [];
  if (newNetCookie) savedCookies.push(tr("网易云"));
  if (newQqCookie) savedCookies.push(tr("QQ 音乐"));
  MLD.tools.closeDrawer();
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

/* ---------------- 全自动弹窗 ---------------- */
function openAutoModal() {
  if (!(S.config.music_dirs || []).length) {
    toast(tr("请先在「目录设置」里添加音乐库路径"), "err");
    return MLD.settings.openDrawer();
  }
  const scope = S.selAlbums.size;
  MLD.ui.showModal(tr("全自动整理"), tr("全库走完整流程：扫描 → 专辑匹配 → 纯音乐 → 下载/补轴 → 本地修复 → 简繁/中英/抬头"), `
    <div class="checks">
      <label><input type="checkbox" id="autoDry"> ${tr("仅预检，不写入任何文件")}</label>
      <label><input type="checkbox" id="autoLocal" checked> ${tr("本地修复：乱码、时间轴、文件名、重复行，并统一简繁/中英/抬头")}</label>
      <label><input type="checkbox" id="autoDl" checked> ${tr("匹配缺失歌词 / 已有歌词但无时间轴（智能择优源）")}</label>
      <label><input type="checkbox" id="autoAlbum" checked> ${tr("先自动匹配平台专辑；失败后按单曲逐首补")}</label>
      <label><input type="checkbox" id="autoInst" checked> ${tr("纯音乐自动写占位歌词")}</label>
      <label><input type="checkbox" id="autoMeta" checked> ${tr("自动补齐歌词抬头（ti / ar / al）")}</label>
      <label><input type="checkbox" id="autoTag"> ${tr("同时刮削音频标签 / 封面（会改写音频文件并嵌入封面）")}</label>
      <label><input type="checkbox" id="autoScope" ${scope ? "" : "disabled"} ${scope ? "checked" : ""}> ${tr("仅处理已选 {n} 张专辑（不勾选则整个音乐库）", { n: scope || 0 })}</label>
    </div>
    <div class="hint">${tr("简繁：{zh}；中英：{bi}。真正写入前会在原目录留底并做写后校验，校验不过自动还原；勾选「仅预检」则只报告计划，不改任何文件。", {
      zh: esc({off: tr("不转换"), t2s: tr("繁转简"), s2t: tr("简转繁")}[S.zhMode] || S.zhMode),
      bi: esc({inter: tr("交错"), merge: tr("合并"), std: tr("标准")}[S.bi] || S.bi),
    })}</div>
    <div class="cand-foot"><button class="btn small ghost" id="autoCancel">${tr("取消")}</button>
      <button class="btn primary" id="autoStart">${tr("开始整理")}</button></div>`);
  $("#autoCancel").addEventListener("click", () => MLD.ui.hideModal());
  $("#autoStart").addEventListener("click", async () => {
    const body = {
      dry_run: $("#autoDry").checked,
      local_fix: $("#autoLocal").checked,
      download: $("#autoDl").checked,
      tag_fix: $("#autoTag").checked,
      album_match: $("#autoAlbum").checked,
      instrumental: $("#autoInst").checked,
      fill_meta: $("#autoMeta").checked,
      zh_convert: S.zhMode === "t2s",
      zh: S.zhMode,
      bi: S.bi || "std",
    };
    if ($("#autoScope").checked && S.selAlbums.size) body.album_ids = Array.from(S.selAlbums);
    MLD.ui.hideModal();
    await MLD.actions.startJob(MLD.net.api("/api/auto", { method: "POST", body: JSON.stringify(body) }), tr("启动全自动"));
  });
}

  MLD.pages.settings = { saveConfig, openAutoModal };
})(window.MLD = window.MLD || {});
