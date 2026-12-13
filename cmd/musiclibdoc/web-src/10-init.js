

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
      categories: orgCategoryTablePayload().categories,
      regions: orgRegionsPayload(),
    },
    notify: notifyFormBody(),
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
  const netBox = $("#cfgCookieNetease"); if (netBox) netBox.value = "";
  const qqBox = $("#cfgCookieQq"); if (qqBox) qqBox.value = "";
  renderCookieSaved();
  const savedCookies = [];
  if (newNetCookie) savedCookies.push(tr("网易云"));
  if (newQqCookie) savedCookies.push(tr("QQ 音乐"));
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

/* ---------------- 全自动弹窗 ---------------- */
function openAutoModal() {
  if (!(S.config.music_dirs || []).length) {
    toast(tr("请先在「目录设置」里添加音乐库路径"), "err");
    return openDrawer();
  }
  const scope = S.selAlbums.size;
  showModal(tr("全自动整理"), tr("全库走完整流程：扫描 → 专辑匹配 → 纯音乐 → 下载/补轴 → 本地修复 → 简繁/中英/抬头"), `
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
  $("#autoCancel").addEventListener("click", hideModal);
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
    hideModal();
    await startJob(api("/api/auto", { method: "POST", body: JSON.stringify(body) }), tr("启动全自动"));
  });
}

/* ---------------- 菜单动作 ---------------- */
function bindMenuActions() {
  const box = $("#toolActions");
  if (!box) return;
  box.addEventListener("click", async e => {
    const b = e.target.closest("[data-mact]");
    if (!b || b.disabled) return;
    const act = b.getAttribute("data-mact");
    const aids = albumScopeIds();
    const tids = selectedTrackIds();
    try {
      switch (act) {
        case "sel_all": selectCurrentList(true); break;
        case "sel_none": selectCurrentList(false); break;
        case "dir_edittags":
          if (!S.dirFilter) return toast(tr("请先在左侧选一个目录"), "err");
          if (!selectedTracksInDir(S.dirFilter).length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
          openDirTagsEditor(S.dirFilter); break;
        case "album_verify":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await verifyContent(aids); break;
        case "album_plan":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await autoProcessAlbums(aids, tr("整理所选（{n} 张）", { n: aids.length })); break;
        case "album_auto":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await autoProcessAlbums(aids); break;
        case "album_match":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          matchAlbums(aids); break;
        case "album_autoresolve": {
          const list = aids.length ? aids : viewAlbums().map(a => a.id);
          if (!list.length) return toast(tr("当前没有可自动匹配的专辑"), "err");
          await resolveAlbums(list, true);
          break;
        }
        case "album_download":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await downloadAlbums(aids); break;
        case "album_resolve":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          resolveAlbums(aids, true); break;
        case "album_tag":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await scrapeAlbumTags(aids); break;
        case "album_redownload":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await downloadAlbums(aids, true); break;
        case "album_mark":
          await markAlbums(aids, "perfect", true); break;
        case "album_fix":
          await batchFixAlbums(aids); break;
        case "track_download":
          await downloadTracks(tids); break;
        case "track_tag":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          await scrapeTrackTags(tids); break;
        case "track_quick_severe":
          await batchFixSelected("high"); break;
        case "track_quick_warn":
          await batchFixSelected("warn"); break;
        case "track_mark":
        case "track_perfect":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          confirmDo(tr("跳过并锁定"), tr("将把选中的 {n} 首标为「已处理」。歌词文件不会被修改，之后不会反复提示这些问题。", { n: tids.length }), tr("确认锁定"), () => flagTracks(tids, "perfect", true));
          break;
        case "track_inst":
          await flagTracks(tids, "instrumental", true); break;
        case "track_clear":
          await flagTracks(tids, "clear", false); break;
        case "track_bilingual":
          await batchFixTracks(["merge_bilingual"]); break;
        case "track_quickfix":
          await batchFixTracks([]); break;
        case "track_verify":
          await verifyContent([], tids); break;
      }
    } catch (err) {
      toast(tr("操作失败：{error}", { error: err.message }), "err");
    }
  });
}

/* ---------------- 事件绑定 ---------------- */
function bindEvents() {
  $("#stats").addEventListener("click", e => {
    const stat = e.target.closest("[data-stat]");
    if (stat) openStatTracks(stat.getAttribute("data-stat"));
  });
  $("#btnSettings").addEventListener("click", () => openDrawer("library"));
  const themeBtn = $("#btnTheme");
  if (themeBtn) themeBtn.addEventListener("click", () => openDrawer("appearance"));
  const langSel = $("#cfgLang");
  if (langSel) {
    langSel.value = currentLang();
    langSel.addEventListener("change", () => {
      setLang(langSel.value);
      location.reload();
    });
  }
  const sb = $("#btnSidebar");
  if (sb) sb.addEventListener("click", () => setSidebar(!document.body.classList.contains("side-open")));
  const sbc = $("#btnSidebarClose");
  if (sbc) sbc.addEventListener("click", () => setSidebar(false));
  const mt = $("#btnMoreTools");
  if (mt) mt.addEventListener("click", () => setMoreTools(!$("#menuSettings").classList.contains("more-open")));
  $("#drawerClose").addEventListener("click", closeDrawer);
  const drawerTabs = $("#drawerTabs");
  if (drawerTabs) drawerTabs.addEventListener("click", e => {
    const b = e.target.closest("[data-dtab]");
    if (!b) return;
    setDrawerTab(b.getAttribute("data-dtab"));
  });
  $("#cfgSave").addEventListener("click", saveConfig);
  const btnOrgPreview = $("#btnOrgPreview");
  if (btnOrgPreview) btnOrgPreview.addEventListener("click", previewOrganize);
  // 两个开关勾掉时灰掉它管着的输入框：免得用户改了规则/映射，却发现没生效。
  const regionOn = $("#cfgOrgRegionOn");
  if (regionOn) regionOn.addEventListener("change", () => {
    $$("#cfgOrgCategories, #cfgOrgRegionDefault").forEach(el => { el.disabled = !regionOn.checked; });
    $$("#orgCatDirRows input").forEach(el => { el.disabled = !regionOn.checked; });
  });
  // 地区类别表：行内编辑与「新增类别」。
  bindCatDirRows();
  const btnCatDirAdd = $("#btnCatDirAdd");
  if (btnCatDirAdd) btnCatDirAdd.addEventListener("click", () => {
    if (!catDirRows.length) catDirRows = catDirSeedRows();
    // 末尾已经是一行空的，就别再叠一行空的：否则满屏「新类别」看不出真假。
    const lastRow = catDirRows[catDirRows.length - 1];
    const blank = lastRow && !String(lastRow.cat || "").trim()
      && !String(lastRow.dir || "").trim() && !String(lastRow.codes || "").trim();
    if (!blank) {
      catDirRows.push({ cat: "", dir: "", codes: "" });
      renderCatDirRows();
    }
    const last = $$("#orgCatDirRows [data-k=cat]").pop();
    if (last) { last.focus(); last.scrollIntoView({ block: "nearest" }); }
  });
  const splitOn = $("#cfgOrgSplitOn");
  if (splitOn) splitOn.addEventListener("change", () => {
    $$("#cfgOrgSplitMode, #cfgOrgSplitMale, #cfgOrgSplitFemale, #cfgOrgSplitGroup")
      .forEach(el => { el.disabled = !splitOn.checked; });
  });

  const btnCueScan = $("#btnCueScan");
  if (btnCueScan) btnCueScan.addEventListener("click", scanCue);
  const cueBody = $("#cueBody");
  if (cueBody) {
    cueBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-cuetag]");
      if (tagBtn) { tagCue(tagBtn); return; }
      const btn = ev.target.closest("[data-cuesplit]");
      if (btn) splitCue(btn);
    });
  }
  const btnOrgRun = $("#btnOrgRun");
  if (btnOrgRun) btnOrgRun.addEventListener("click", runOrganize);
  const selOrgStyle = $("#cfgOrgStyle");
  if (selOrgStyle) selOrgStyle.addEventListener("change", applyOrgPreset);
  const btnOrgDetect = $("#btnOrgDetect");
  if (btnOrgDetect) btnOrgDetect.addEventListener("click", detectOrgStyle);
  const btnRegionCheck = $("#btnRegionCheck");
  if (btnRegionCheck) btnRegionCheck.addEventListener("click", runRegionCheck);
  // 左侧「待整理」下的两个页面：和歌手/专辑、目录一样是四个互斥的 tab。
  // 工具页入口：待整理 / CUE 分割 / 最近入库，和歌手-专辑、目录互斥。
  $$(".side-tab[data-tool]").forEach(b => b.addEventListener("click", () => {
    const name = b.getAttribute("data-tool");
    if (S.toolPage === name) return;
    openToolPage(name);
  }));
  // 工具页左侧的文件夹分组：只过滤右侧列表，不重新请求。
  const toolTree = $("#toolTree");
  if (toolTree) {
    toolTree.addEventListener("click", (ev) => {
      const row = ev.target.closest("[data-intake-id]");
      if (row) {
        S.intakeSel = row.getAttribute("data-intake-id");
        renderIntakeList();
        renderIntakeDetail();
        return;
      }
      const b = ev.target.closest("[data-folder]");
      if (!b) return;
      setToolFolder(S.toolPage, b.getAttribute("data-folder") || "");
      renderToolFolders();
      if (S.toolPage === "organize" && S.orgPreviewData) renderOrganizePreview(S.orgPreviewData);
      if (S.toolPage === "cue" && S.cueData) renderCueList(S.cueData);
    });
  }
  const intakeScopeTabs = $("#intakeScopeTabs");
  if (intakeScopeTabs) {
    intakeScopeTabs.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-intake-scope]");
      if (btn) setIntakeScope(btn.getAttribute("data-intake-scope"));
    });
  }
  const btnIntakeReload = $("#btnIntakeReload");
  if (btnIntakeReload) btnIntakeReload.addEventListener("click", () => loadIntakeQueue());
  // 整理参数统一放回设置里：工作台的「整理设置」只是打开设置抽屉的快捷入口。
  const btnToolCfg = $("#btnToolCfg");
  if (btnToolCfg) btnToolCfg.addEventListener("click", () => openDrawer("library"));
  // 地区缓存列表里的「忘记」：删掉一条，下次识别会重新查。
  const orgRegionBody = $("#orgRegionBody");
  if (orgRegionBody) {
    orgRegionBody.addEventListener("click", (ev) => {
      const btn = ev.target.closest("[data-regionforget]");
      if (btn) {
        forgetRegion(btn.getAttribute("data-regionforget"));
        return;
      }
      // 「归类」：把同行输入框里的类别固定给这位艺人。
      const setBtn = ev.target.closest("[data-regionset]");
      if (setBtn) {
        const key = setBtn.getAttribute("data-regionset");
        const inp = ev.target.closest("td").querySelector("[data-regioncat]");
        setRegionCategory(key, inp ? inp.value : "");
      }
    });
  }
  // 预览表格代理：[data-orgsrc] 按钮 = 手动入库单条
  const orgPreviewBody = $("#orgPreviewBody");
  if (orgPreviewBody) {
    orgPreviewBody.addEventListener("click", (ev) => {
      const tagBtn = ev.target.closest("[data-orgtag]");
      if (tagBtn) {
        openOrgTagEditor(tagBtn.getAttribute("data-orgtag"));
        return;
      }
      const albumTagBtn = ev.target.closest("[data-orgalbumtag]");
      if (albumTagBtn) {
        openOrgAlbumTagEditor(albumTagBtn.getAttribute("data-orgalbumtag"), albumTagBtn.getAttribute("data-orgalbumtaglabel") || "");
        return;
      }
      const albumBtn = ev.target.closest("[data-orgalbum]");
      if (albumBtn) {
        organizeAlbum(albumBtn.getAttribute("data-orgalbum"), albumBtn.getAttribute("data-orgalbumname") || "", albumBtn);
        return;
      }
      const btn = ev.target.closest("[data-orgsrc]");
      if (!btn) return;
      const row = btn.closest("tr");
      const input = row ? row.querySelector(".org-dst") : null;
      const dst = input ? input.value.trim() : "";
      const res = row ? row.querySelector(".org-res") : null;
      if (!dst) {
        if (res) { res.style.color = "#c0392b"; res.textContent = tr("目标路径不能为空"); }
        return;
      }
      const overwrite = btn.getAttribute("data-orgov") === "1";
      if (overwrite && !window.confirm(tr("库里已有同名文件，入库会把它替换掉（旧文件删除，不能恢复）。确定覆盖？"))) return;
      organizeOne(btn.getAttribute("data-orgsrc"), dst, overwrite, row);
    });
  }
  const btnAuditOpen = $("#btnAuditOpen");
  if (btnAuditOpen) btnAuditOpen.addEventListener("click", openAuditHistory);
  const btnAutoRun = $("#btnAutoRun");
  if (btnAutoRun) btnAutoRun.addEventListener("click", triggerAutoScrape);
  const btnNotifyTestEmail = $("#btnNotifyTestEmail");
  if (btnNotifyTestEmail) btnNotifyTestEmail.addEventListener("click", () => testNotifyChannel("email"));
  const btnNotifyTestWecom = $("#btnNotifyTestWecom");
  if (btnNotifyTestWecom) btnNotifyTestWecom.addEventListener("click", () => testNotifyChannel("wecom"));
  const btnDirProbe = $("#btnDirProbeRefresh");
  if (btnDirProbe) btnDirProbe.addEventListener("click", () => refreshDirProbe(btnDirProbe));
  const btnPwd = $("#btnPwdSave");
  if (btnPwd) btnPwd.addEventListener("click", async () => {
    const username = $("#cfgUser").value.trim();
    const password = $("#cfgPwd").value;
    const curInput = $("#cfgPwdCur");
    const current_password = curInput ? curInput.value : "";
    if (!current_password) return toast(tr("请先填写当前密码"), "err");
    if (password && password.length < 8) return toast(tr("新密码至少 8 位"), "err");
    if (!password && !username) return toast(tr("没有要修改的内容"), "err");
    try {
      const r = await api("/api/password", {
        method: "POST", body: JSON.stringify({ username, password, current_password })
      });
      $("#cfgPwd").value = "";
      if (curInput) curInput.value = "";
      if (password) {
        toast(tr("账号密码已更新，其它设备的登录已失效，请重新登录"), "ok");
        setTimeout(() => location.replace((API_BASE || "") + "/"), 800);
      } else {
        toast(tr("账号已更新：{name}", { name: r.username || username }), "ok");
      }
      refreshData();
    } catch (e) {
      toast(tr("保存失败：{error}", { error: e.message }), "err");
    }
  });
  const btnLogout = $("#btnLogout");
  if (btnLogout) btnLogout.addEventListener("click", async () => {
    btnLogout.disabled = true;
    try {
      await api("/api/logout", { method: "POST", body: "{}" });
    } catch (e) {
      // 会话已失效也照样回登录页
    }
    location.replace((API_BASE || "") + "/login.html");
  });
  ["Netease", "Qq"].forEach(k => {
    const input = $("#cfgCookie" + k);
    if (input) {
      input.addEventListener("input", () => invalidateCookieState(k));
      input.addEventListener("change", scheduleCookieCheck);
    }
  });
  [["Netease", "netease"], ["Qq", "qq"]].forEach(([k, p]) => {
    const btn = $("#ckClear" + k);
    if (btn) btn.addEventListener("click", () => clearCookie(p, k, btn));
  });
  $("#btnProbe").addEventListener("click", () => loadSourceHealth(true));
  $("#btnNetprobe").addEventListener("click", runNetprobe);
  const btnCache = $("#btnCacheClear");
  if (btnCache) btnCache.addEventListener("click", clearPlayCache);
  const btnCoverGc = $("#btnCoverGc");
  if (btnCoverGc) btnCoverGc.addEventListener("click", clearCoverCache);
  const btnAliases = $("#btnArtistLookup");
  if (btnAliases) btnAliases.addEventListener("click", lookupArtistAliases);

  $("#btnScan").addEventListener("click", async () => {
    if (!(S.config.music_dirs || []).length) { toast(tr("请先添加音乐目录"), "err"); return openDrawer(); }
    const full = !!($("#scanFull") && $("#scanFull").checked);
    await startJob(api("/api/scan", { method: "POST", body: JSON.stringify(Object.assign({ bi: S.bi || "std" }, full ? { full: true } : {})) }),
                   full ? tr("扫描（全量）") : tr("扫描"));
  });

  $("#btnAuto").addEventListener("click", openAutoModal);
  $("#btnSelectAll").addEventListener("click", () => {
    if (S.view === "detail" && S.currentAlbum) {
      // 专辑详情里「全选当前」= 勾上这张专辑的所有曲目，方便批量标记
      const al = (S.lib.albums || []).find(a => a.id === S.currentAlbum);
      (al && al.tracks || []).forEach(t => S.selTracks.add(t.id));
      renderMain();
      return;
    }
    // 列表/曲目页只选当前这一屏列表，不再悄悄选全库
    selectCurrentList(true);
  });
  $("#btnClearSel").addEventListener("click", () => {
    S.selAlbums.clear(); S.selArtists.clear(); S.selTracks.clear();
    renderTree(); renderMain();
  });
  bindMenuActions();
  $("#btnReport").addEventListener("click", () => { window.location.href = API_BASE + "/api/report?format=csv"; });
  $("#btnCheckUpdate").addEventListener("click", checkUpdateNow);
  $("#dryRun").addEventListener("change", e => { S.dryRun = e.target.checked; });
  window.addEventListener("resize", syncJobbarSpace);
  const zhEl = $("#zhMode"), biEl = $("#biMode");
  zhEl.value = localStorage.getItem("ld_zh") || "off";
  S.zhMode = zhEl.value;
  zhEl.addEventListener("change", e => {
    S.zhMode = e.target.value;
    localStorage.setItem("ld_zh", S.zhMode);
  });
  biEl.value = localStorage.getItem("ld_bi") || "inter";
  S.bi = biEl.value;
  biEl.addEventListener("change", e => {
    S.bi = e.target.value;
    localStorage.setItem("ld_bi", S.bi);
  });

  $$("#sideTabs .side-tab[data-stab]").forEach(b => b.addEventListener("click", () => {
    if (S.toolPage) closeToolPage();
    const tab = b.getAttribute("data-stab");
    if (tab === S.sideTab) return;
    // 两种模式各自保存/还原状态，互不干扰；不再共用一套字段、不再硬重置。
    saveMode(S.sideTab);
    restoreMode(tab);
    $$("#sideTabs .side-tab[data-stab]").forEach(x => x.classList.toggle("active", x === b));
    const input = $("#treeSearch");
    if (input) {
      input.value = S.treeSearch;
      input.placeholder = tab === "dir" ? tr("搜索目录 / 歌曲") : tr("搜索歌手 / 专辑 / 歌曲");
    }
    renderTree();
    renderMain();
  }));
  $("#treeSearch").addEventListener("input", e => { S.treeSearch = e.target.value; renderTree(); });
  bindGridSearch();
  $("#jobDetail").addEventListener("click", () => openJobDetail());
  $("#jobModalClose").addEventListener("click", closeJobDetail);
  $("#jobClose").addEventListener("click", () => { $("#jobbar").classList.add("hidden"); $("#jobbarSlot").classList.add("hidden"); syncJobbarSpace(); });
  $("#jobCancel").addEventListener("click", cancelJob);
  $("#modalClose").addEventListener("click", hideModal);
  $("#noticeClose").addEventListener("click", closeNotice);
  $("#noticeClose2").addEventListener("click", closeNotice);
  // Esc 也能关弹窗（鼠标误点不用管，键盘更稳）
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape") return;
    if (!$("#noticeModal").classList.contains("hidden")) return closeNotice();
    if (!$("#jobModal").classList.contains("hidden")) return closeJobDetail();
    if (!$("#modal").classList.contains("hidden")) return hideModal();
    if (!$("#drawer").classList.contains("hidden")) return closeDrawer();
  });
  $("#noticeCopy").addEventListener("click", async () => {
    const text = NOTICE.msg || "";
    try {
      await navigator.clipboard.writeText(text);
      toast(tr("已复制到剪贴板"));
    } catch (e) {
      const ta = document.createElement("textarea");
      ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.select();
      try { document.execCommand("copy"); toast(tr("已复制到剪贴板")); }
      catch (_) { toast(tr("复制失败，请手动选中文本"), "err"); }
      ta.remove();
    }
  });
}

/* ---------------- 启动 ---------------- */
async function loadVersion() {
  try {
    const r = await fetch(apiUrl("/api/health"), { cache: "no-store" });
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
        const r = await fetch(apiUrl("/api/health"), { cache: "no-store" });
        const j = await r.json();
        if (j && typeof j.uptime === "number") {
          $("#aboutUptime").textContent = formatUptime(j.uptime);
        }
      } catch (_) {}
    }, 5000);
  } catch (e) { /* 版本号取不到不影响使用 */ }
  // 更新提示：顶部 verBadge 旁胶囊 + 关于面板完整展示。
  try {
    const r = await fetch(apiUrl("/api/update"), { method: "POST" });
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
async function checkUpdateNow() {
  const btn = $("#btnCheckUpdate");
  const status = $("#aboutUpdateStatus");
  const card = $("#aboutUpdateCard");
  if (btn) { btn.disabled = true; btn.textContent = tr("检查中…"); }
  if (status) { status.textContent = tr("正在从 GitHub 拉取…"); status.style.color = ""; status.classList.remove("muted"); }
  try {
    const r = await fetch(apiUrl("/api/update?force=1"), { method: "POST" });
    const j = await r.json();
    updateAboutPanel(j);
  } catch (e) {
    if (status) { status.textContent = tr("检查失败：网络问题或 GitHub 不可达"); status.classList.add("muted"); }
    if (card) card.classList.add("hidden");
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = tr("立即检查更新"); }
  }
}

(async function boot() {
  markEmbedded();
  applyI18nDOM(document);
  // 双保险：旧缓存页面/网关直接打开时，先看后端是否还没完成首次设置。
  // 未设置管理员凭据就回登录页，避免主界面先渲染再弹设置抽屉。
  try {
    const health = await api("/api/health");
    S.viewer = !!(health && health.viewer);
    if (S.viewer) document.body.classList.add("viewer");
    if (health && health.config_corrupt) {
      const bar = $("#configCorruptBar");
      if (bar) {
        bar.classList.remove("hidden");
        $("#configCorruptText").textContent =
          tr("配置文件损坏，已停止首次设置与配置写入。") +
          (health.config_backup ? tr(" 可用恢复源：{path}", { path: health.config_backup }) : tr(" 未找到可用备份。"));
        if (!health.config_restore_allowed) $("#btnRestoreConfig").hidden = true;
      }
    }
    if (health && (health.first_setup || health.must_change_password)) {
      location.replace((API_BASE || "") + "/login.html");
      return;
    }
  } catch (e) { /* 探不到就继续正常启动 */ }
  initTheme();
  bindEvents();
  const restoreCfgBtn = $("#btnRestoreConfig");
  if (restoreCfgBtn) {
    restoreCfgBtn.addEventListener("click", async () => {
      if (!confirm(tr("从最近的配置备份恢复会覆盖当前 config.json，继续？"))) return;
      restoreCfgBtn.disabled = true;
      restoreCfgBtn.textContent = tr("恢复中…");
      try {
        const r = await fetch(apiUrl("/api/config/restore-corrupt"), { method: "POST" });
        const j = await r.json().catch(() => ({}));
        if (!r.ok) { const err = new Error(j.error || ("HTTP " + r.status)); err.api = j.error ? j : { error: err.message }; throw err; }
        toast(tr("配置已恢复，正在重新载入"), "ok");
        setTimeout(() => location.reload(), 700);
      } catch (e) {
        toast(tr("恢复失败：{error}", { error: trApi(e.api || { error: e.message }) }), "err");
        restoreCfgBtn.disabled = false;
        restoreCfgBtn.textContent = tr("从备份恢复配置");
      }
    });
  }
  // 手机：默认收起歌手栏，操作按钮先显示常用几项；桌面全部展开
  if (isNarrow()) { setSidebar(false); setMoreTools(false); } else { setMoreTools(true); }
  try { window.matchMedia("(max-width: 720px)").addEventListener("change", e => {
    if (e.matches) { setSidebar(false); setMoreTools(false); }
  }); } catch (e) { /* 老浏览器忽略 */ }
  // 浏览器 tab 切走再回来时，兜底刷新任务进度：防止切走期间后端已完成、
  // 轮询仍在跑但 DOM 被浏览器隐藏期间的中间态被丢掉，或用户在切走
  // 期间手点了「收起」又忘了进度条还在后台跑。
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") {
      if (S.jobId) loadStatus().catch(() => {});
      checkLibraryAutoRefresh().catch(() => {}); // 补一次曲库变化检测
    }
  });
  loadVersion();
  // 放在 try 之外：即使曲库接口暂时失败，按钮锁也要跟着后端槽位走。
  ensureScanBusyPoll(); // 跨客户端占用：别的设备在扫描时锁住「扫描音乐库」
  try {
    await loadConfig();
    await loadStatus();
    await loadLibrary();
    _libStatsSig = JSON.stringify(S.stats || {}); // 建立基线，避免首次轮询误报
    startLibraryAutoRefresh();
    // 首次使用引导：没有音乐目录时自动打开设置抽屉的「乐库目录」tab。
    // 首次安装直接在登录页设置管理员账号和密码，登录后在这里引导填音乐目录。
    if (!(S.config.music_dirs || []).length) {
      toast(tr("首次使用：请先填写音乐库目录"), "ok");
      setTimeout(() => openDrawer("library"), 600);
    }
  } catch (e) {
    toast(tr("初始化失败：{error}", { error: e.message }), "err");
  }
})();
