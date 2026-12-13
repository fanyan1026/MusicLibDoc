import { expect, expectNoHorizontalOverflow, openHome, test } from "./fixtures.mjs";

test.describe("登录页语言", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("切换英文后刷新仍保持英文", async ({ page }) => {
    await page.goto("/login.html");
    await expect(page.locator("#go")).toBeEnabled();
    const reloaded = page.waitForEvent("domcontentloaded");
    await page.locator("#langSel").selectOption("en");
    await reloaded;

    await expect(page.locator("#langSel")).toHaveValue("en");
    await expect(page.locator("#modeTitle")).toHaveText("Sign in");
    await expect(page.locator("#go")).toHaveText("Enter");
    expect(await page.evaluate(() => localStorage.getItem("ld_lang"))).toBe("en");
  });
});

test("设置内切英文后保持生效，390px 下关键控件不溢出", async ({ page }) => {
  await openHome(page);
  await page.locator("#btnSettings").click();
  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator("#cfgLang")).toBeVisible();
  const reloaded = page.waitForEvent("domcontentloaded");
  await page.locator("#cfgLang").selectOption("en");
  await reloaded;

  await expect(page.locator("#btnSettings")).toHaveText("Settings");
  expect(await page.evaluate(() => localStorage.getItem("ld_lang"))).toBe("en");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator("#cfgLang")).toHaveValue("en");
  await expect(page.locator('[data-dtab="appearance"]')).toHaveText("Appearance settings");
  await expectNoHorizontalOverflow(page);
  await expect(page.locator("#cfgSave")).toHaveText("Save settings");
  await expect(page.locator("#cfgSave")).toBeInViewport();
});

test("新后端错误按详情码翻译，旧任务仍兼容中文正则", async ({ page }) => {
  await openHome(page);
  const text = await page.evaluate(() => {
    window.MLD.i18n.setLang("en");
    return {
      api: window.MLD.i18n.trApi({
        code: "mark_save_failed",
        error: "标记保存失败：磁盘已满",
        params: { detail: "磁盘已满", detail_code: "internal_error" },
      }),
      message: window.MLD.i18n.trJobMessage({
        message_code: "scan_roots_unreadable",
        message: "音乐目录不可读取",
        message_params: { roots: "/music, /music2", detail: "应用账号对该目录无读取权限：/music", detail_code: "internal_error" },
      }),
      log: window.MLD.i18n.trJobLog({
        l: "error",
        log_code: "lyrics_save_failed",
        m: "下载结果：1 首曲库保存失败：磁盘已满",
        log_params: { n: 1, detail: "磁盘已满", detail_code: "internal_error" },
      }),
      result: window.MLD.i18n.trJobResult({
        reason: "磁盘已满",
        reason_params: { detail: "磁盘已满", detail_code: "internal_error" },
      }),
      explicit: window.MLD.i18n.trApi({
        code: "lyrics_write_failed",
        error: "permission denied",
        params: { detail: "permission denied", detail_code: "lrc_write_io" },
      }),
      info: window.MLD.i18n.trJobLog({
        l: "info",
        log_code: "verify_item",
        m: "Song：纯音乐",
        log_params: { name: "Song", detail: "纯音乐" },
      }),
      legacy: window.MLD.i18n.trJobResult({ reason: "音频重命名 → Song.flac（歌词同步改名）" }),
      pathError: window.MLD.i18n.trApi({
        code: "audio_read_denied",
        error: "应用账号无权读取该音频文件：应用账号对该目录无读取权限：/music/a",
        params: { path: "/music/a/b.flac" },
      }),
      englishDetail: window.MLD.i18n.trApi({
        code: "port_write_failed",
        error: "端口写入失败：permission denied",
        params: { detail: "permission denied", detail_code: "internal_error" },
      }),
      warn: window.MLD.i18n.trJobLog({
        l: "warn",
        log_code: "organize_warning",
        m: "warn",
        log_params: {
          detail: "「待整理」目录在目标音乐库内部：扫描会先把这里的文件当成正式曲目收录，建议放到音乐库之外",
          detail_code: "internal_error",
        },
      }),
      collect: window.MLD.i18n.trJobMessage({
        message_code: "organize_collect_failed",
        message: "读取待整理目录失败",
        message_params: { dir: "/vol2/inbox", detail: "permission denied", detail_code: "internal_error" },
      }),
      preview: window.MLD.i18n.trApi({
        code: "organize_preview_failed",
        error: "整理预览失败：permission denied",
        params: { dir: "/vol2/inbox", detail: "permission denied", detail_code: "internal_error" },
      }),
    };
  });

  const internal = "The operation failed because of an internal error. Check the server or task log for details.";
  expect(text.api).toBe(`Failed to save the mark: ${internal}`);
  expect(text.message).toBe("Music directories are not readable; scan aborted: /music, /music2. Check that the app account can read these directories.");
  expect(text.log).toBe(`Save result: failed to save 1 tracks to the library: ${internal}`);
  expect(text.result).toBe(internal);
  expect(text.explicit).toBe("File write failed: permission denied");
  expect(text.info).toBe("Song: Instrumental");
  expect(text.legacy).toBe("Audio renamed → Song.flac (lyrics renamed too)");
  // 路径类诊断走结构化参数，不能被兜底文案吞掉。
  expect(text.pathError).toBe("The app account cannot read this audio file: /music/a/b.flac. Add the music directory in “Settings → Apps → MusicLibDoc → Access permissions”, then restart");
  // 原文已是英文时保留具体错误，不替换成通用内部错误。
  expect(text.englishDetail).toBe("Failed to write the port: permission denied");
  // 中文告警若已有旧句式翻译，也优先保留翻译结果。
  expect(text.warn).toBe("Warning: The unsorted directory is inside the target music library: scanning will treat its files as regular tracks first. Put it outside the music library instead.");
  // 整理类失败也展示具体目录，而不是通用内部错误。
  expect(text.collect).toBe("Could not read the unsorted directory; no files were moved this run: /vol2/inbox");
  expect(text.preview).toBe("Failed to build the organize preview for /vol2/inbox. Check that the unsorted directory exists and is readable.");
});

test("trId 按稳定 id 取英文，中文回退调用点默认值", async ({ page }) => {
  await openHome(page);
  const text = await page.evaluate(() => {
    window.MLD.i18n.setLang("en");
    const en = window.MLD.i18n.trId("ui.batch.skip.reason", "原因");
    const enVars = window.MLD.i18n.trId("ui.batch.skip.hint", "默认值不应出现");
    window.MLD.i18n.setLang("zh-CN");
    const zh = window.MLD.i18n.trId("ui.batch.skip.reason", "原因");
    return { en, enVars, zh };
  });
  expect(text.en).toBe("Reason");
  expect(text.enVars).toBe("These tracks were left unchanged. Fix the reason and select them again to retry.");
  // 中文界面用调用点默认值，所以改中文措辞不会影响英文表。
  expect(text.zh).toBe("原因");
});

test("跳过弹窗超过 100 条时提示剩余数量", async ({ page }) => {
  await openHome(page);
  await page.evaluate(() => {
    window.MLD.i18n.setLang("en");
    window.MLD.main.showFlagSkipped("Mark", Array.from({ length: 101 }, (_, i) => ({
      name: `t${i}.flac`,
      reason_code: "flag_lyrics_missing",
      reason_params: {},
    })));
  });
  await expect(page.locator("#modal")).toBeVisible();
  // 表格只渲染前 100 条，第 101 条只在副标题里计数，不能静默丢弃。
  await expect(page.locator("#modalBody tbody tr")).toHaveCount(100);
  await expect(page.locator("#modalSub")).toContainText("1 more not shown");
});

test("前端模块命名空间与初始化注册表已加载", async ({ page }) => {
  await openHome(page);
  const loaded = await page.evaluate(() => ({
    dom: typeof window.MLD?.dom?.$ === "function",
    net: typeof window.MLD?.net?.api === "function",
    detail: typeof window.MLD?.detail?.renderDetail === "function",
    detailGrid: typeof window.MLD?.detail?.viewAlbums === "function"
      && typeof window.MLD?.detail?.renderGrid === "function"
      && typeof window.MLD?.detail?.bindGridSearch === "function",
    detailCard: typeof window.MLD?.detail?.trackActionPlan === "function"
      && typeof window.MLD?.detail?.trackFixLabel === "function"
      && typeof window.MLD?.detail?.albumTrackCardHtml === "function",
    detailPage: typeof window.MLD?.detail?.albumDetailPlan === "function"
      && typeof window.MLD?.detail?.openAlbum === "function"
      && typeof window.MLD?.detail?.isNarrow === "function",
    settings: typeof window.MLD?.settings?.openDrawer === "function",
    confirm: typeof window.MLD?.ui?.confirmDo === "function",
    modal: typeof window.MLD?.ui?.showModal === "function"
      && typeof window.MLD?.ui?.hideModal === "function"
      && typeof window.MLD?.ui?.isCurrentModalRequest === "function",
    candidates: typeof window.MLD?.ui?.openCandidates === "function"
      && typeof window.MLD?.ui?.candidateSearchBar === "function"
      && typeof window.MLD?.ui?.candidateCardsHtml === "function",
    editor: typeof window.MLD?.ui?.previewTrack === "function"
      && typeof window.MLD?.ui?.openTrackMetaEditor === "function"
      && typeof window.MLD?.ui?.openMetaEditor === "function"
      && typeof window.MLD?.ui?.openEditor === "function",
    metaEditor: typeof window.MLD?.ui?.openAlbumTagPreview === "function"
      && typeof window.MLD?.ui?.metaCoverBlock === "function"
      && typeof window.MLD?.ui?.wireMetaCover === "function"
      && typeof window.MLD?.ui?.pickImageAsJPEG === "function"
      && typeof window.MLD?.ui?.cssAttr === "function",
    lyricEditor: typeof window.MLD?.ui?.saveEditor === "function",
    playback: typeof window.MLD?.ui?.playTrack === "function"
      && typeof window.MLD?.ui?.lyricHtml === "function"
      && typeof window.MLD?.ui?.lyricRowsHtml === "function"
      && typeof window.MLD?.ui?.reportAudioError === "function",
    library: typeof window.MLD?.library?.loadLibrary === "function"
      && typeof window.MLD?.library?.ensureTracks === "function"
      && typeof window.MLD?.library?.tracksPending === "function",
    libraryLoad: typeof window.MLD?.library?.loadStatus === "function"
      && typeof window.MLD?.library?.ensureTracks === "function"
      && typeof window.MLD?.library?.tracksPending === "function",
    libraryStats: typeof window.MLD?.library?.renderStats === "function"
      && typeof window.MLD?.library?.openStatTracks === "function"
      && typeof window.MLD?.library?.statRows === "function",
    libraryRows: typeof window.MLD?.library?.renderTrackResults === "function"
      && typeof window.MLD?.library?.renderDirTracks === "function"
      && typeof window.MLD?.library?.handleTrackTool === "function",
    libraryRowShared: typeof window.MLD?.library?.statRowHtml === "function"
      && typeof window.MLD?.library?.handleTrackTool === "function",
    libraryTrackStats: typeof window.MLD?.library?.renderTrackResults === "function",
    libraryDirTracks: typeof window.MLD?.library?.renderDirTracks === "function",
    detailPager: typeof window.MLD?.detail?.setPager === "function"
      && typeof window.MLD?.detail?.albumDetailPlan === "function"
      && typeof window.MLD?.detail?.handleDetailAction === "function"
      && typeof window.MLD?.detail?.pagerHtml === "function"
      && typeof window.MLD?.detail?.renderGrid === "function",
    tree: typeof window.MLD?.tree?.renderTree === "function"
      && typeof window.MLD?.tree?.renderDirTree === "function"
      && typeof window.MLD?.tree?.buildDirTree === "function"
      && typeof window.MLD?.tree?.dirKey === "function"
      && typeof window.MLD?.tree?.coreNormPath === "function",
    jobs: typeof window.MLD?.jobs?.openJobDetail === "function",
    jobsWatch: typeof window.MLD?.jobs?.watchJob === "function"
      && typeof window.MLD?.jobs?.cancelJob === "function"
      && typeof window.MLD?.jobs?.syncScanBusy === "function"
      && typeof window.MLD?.jobs?.ensureScanBusyPoll === "function"
      && typeof window.MLD?.jobs?.finishWatcher === "function"
      && typeof window.MLD?.jobs?.finishWatcherWithError === "function",
    jobsDetail: typeof window.MLD?.jobs?.renderJob === "function"
      && typeof window.MLD?.jobs?.jobResultHtml === "function"
      && typeof window.MLD?.jobs?.renderJobDetail === "function"
      && typeof window.MLD?.jobs?.closeJobDetail === "function",
    jobsStrip: typeof window.MLD?.jobs?.renderJobList === "function"
      && typeof window.MLD?.jobs?.pollJobs === "function"
      && typeof window.MLD?.jobs?.scheduleLibRefresh === "function",
    jobsModal: typeof window.MLD?.jobs?.openJobDetail === "function"
      && typeof window.MLD?.jobs?.jobStatusText === "function",
    tools: typeof window.MLD?.tools?.setDrawerOpen === "function"
      && typeof window.MLD?.tools?.closeDrawer === "function",
    toolsCategory: typeof window.MLD?.tools?.catDirRowsFromConfig === "function"
      && typeof window.MLD?.tools?.orgCategoryTablePayload === "function"
      && typeof window.MLD?.tools?.orgRegionsPayload === "function"
      && typeof window.MLD?.tools?.fillOrgForm === "function"
      && typeof window.MLD?.tools?.escapeAttr === "function"
      && typeof window.MLD?.tools?.renderCatDirRows === "function",
    toolsPages: typeof window.MLD?.tools?.openToolPage === "function"
      && typeof window.MLD?.tools?.initOrganizeTool === "function"
      && typeof window.MLD?.tools?.initCueTool === "function"
      && typeof window.MLD?.tools?.renderToolFolders === "function"
      && typeof window.MLD?.tools?.toolFilteredItems === "function",
    services: typeof window.MLD?.services?.checkCookies === "function",
    servicesCookie: typeof window.MLD?.services?.clearCookie === "function"
      && typeof window.MLD?.services?.renderCookieSaved === "function"
      && typeof window.MLD?.services?.checkCookies === "function"
      && typeof window.MLD?.services?.renderCookieState === "function"
      && typeof window.MLD?.services?.loadSourceHealth === "function",
    servicesNet: typeof window.MLD?.services?.runNetprobe === "function"
      && typeof window.MLD?.services?.lookupArtistAliases === "function",
    servicesCue: typeof window.MLD?.services?.scanCue === "function"
      && typeof window.MLD?.services?.tagCue === "function"
      && typeof window.MLD?.services?.splitCue === "function",
    helpers: typeof window.MLD?.actions?.withDryRun === "function"
      && typeof window.MLD?.actions?.applyLiveResolveItems === "function"
      && typeof window.MLD?.actions?.renderMainKeepScroll === "function",
    paging: typeof window.MLD?.detail?.pageMeta === "function"
      && typeof window.MLD?.detail?.setPager === "function",
    time: typeof window.MLD?.jobs?.fmtTimeCS === "function"
      && typeof window.MLD?.jobs?.offsetLabel === "function",
    treePath: typeof window.MLD?.tree?.coreNormPath === "function"
      && typeof window.MLD?.tree?.tracksInDir === "function",
    settingsRefresh: typeof window.MLD?.settings?.refreshData === "function"
      && typeof window.MLD?.settings?.startLibraryAutoRefresh === "function",
    settingsDrawer: typeof window.MLD?.settings?.setDrawerTab === "function"
      && typeof window.MLD?.settings?.openAuditHistory === "function"
      && typeof window.MLD?.settings?.fmtBytes === "function",
    settingsOpen: typeof window.MLD?.settings?.openDrawer === "function"
      && typeof window.MLD?.settings?.loadCatDirCandidates === "function",
    settingsPanels: typeof window.MLD?.settings?.loadCacheInfo === "function"
      && typeof window.MLD?.settings?.loadAutoScrapeState === "function"
      && typeof window.MLD?.settings?.loadDirProbe === "function"
      && typeof window.MLD?.settings?.testNotifyChannel === "function",
    settingsCache: typeof window.MLD?.settings?.clearCoverCache === "function"
      && typeof window.MLD?.settings?.clearPlayCache === "function"
      && typeof window.MLD?.settings?.pollCoverBusy === "function",
    settingsAuto: typeof window.MLD?.settings?.triggerAutoScrape === "function"
      && typeof window.MLD?.settings?.pollAutoScrapeUntilIdle === "function",
    settingsNotify: typeof window.MLD?.settings?.notifyFormBody === "function"
      && typeof window.MLD?.settings?.validateNotifyConfig === "function"
      && typeof window.MLD?.settings?.setWecomHookSaved === "function",
    settingsProbe: typeof window.MLD?.settings?.scheduleDirProbe === "function"
      && typeof window.MLD?.settings?.refreshDirProbe === "function"
      && typeof window.MLD?.settings?.dirProbeFailedBlock === "function",
    netUrl: typeof window.MLD?.net?.apiUrl === "function",
    organize: typeof window.MLD?.organize?.previewOrganize === "function"
      && typeof window.MLD?.organize?.orgFormSnapshot === "function"
      && typeof window.MLD?.organize?.organizeOne === "function"
      && typeof window.MLD?.organize?.organizeAlbum === "function"
      && typeof window.MLD?.organize?.runOrganize === "function",
    organizeRender: typeof window.MLD?.organize?.renderOrganizePreview === "function"
      && typeof window.MLD?.organize?.orgBadge === "function"
      && typeof window.MLD?.organize?.orgPreviewMeta === "function"
      && typeof window.MLD?.organize?.orgAlbumKey === "function"
      && typeof window.MLD?.organize?.orgAlbumLabel === "function"
      && typeof window.MLD?.organize?.orgCanPlace === "function"
      && typeof window.MLD?.organize?.orgDropItem === "function",
    organizeTags: typeof window.MLD?.organize?.openOrgTagEditor === "function"
      && typeof window.MLD?.organize?.openOrgAlbumTagEditor === "function",
    intake: typeof window.MLD?.intake?.loadIntakeQueue === "function"
      && typeof window.MLD?.intake?.intakeItemById === "function"
      && typeof window.MLD?.intake?.intakeAlbumKey === "function",
    intakeRender: typeof window.MLD?.intake?.renderIntakeList === "function"
      && typeof window.MLD?.intake?.renderIntakeDetail === "function"
      && typeof window.MLD?.intake?.renderIntakeScopeTabs === "function",
    intakeActions: typeof window.MLD?.intake?.initIntakeTool === "function"
      && typeof window.MLD?.intake?.saveIntakePath === "function"
      && typeof window.MLD?.intake?.triggerIntakeScan === "function",
    intakeTags: typeof window.MLD?.intake?.openIntakeTagEditor === "function",
    intakeMark: typeof window.MLD?.intake?.markIntake === "function"
      && typeof window.MLD?.intake?.intakeAlbumAll === "function"
      && typeof window.MLD?.intake?.markIntakeAlbum === "function"
      && typeof window.MLD?.intake?.revertIntakeAlbum === "function",
    regions: typeof window.MLD?.regions?.loadRegions === "function",
    regionStyle: typeof window.MLD?.regions?.detectOrgStyle === "function"
      && typeof window.MLD?.regions?.applyOrgPreset === "function"
      && typeof window.MLD?.regions?.fillOrgStyles === "function",
    regionView: typeof window.MLD?.regions?.parseCategoryLines === "function"
      && typeof window.MLD?.regions?.categoryLines === "function"
      && typeof window.MLD?.regions?.renderRegions === "function"
      && typeof window.MLD?.regions?.runRegionCheck === "function"
      && typeof window.MLD?.regions?.setRegionCategory === "function",
    settingsPage: typeof window.MLD?.pages?.settings?.saveConfig === "function"
      && typeof window.MLD?.pages?.settings?.configSaveBody === "function"
      && typeof window.MLD?.pages?.settings?.openAutoModal === "function",
    about: typeof window.MLD?.about?.checkUpdateNow === "function",
    nav: typeof window.MLD?.nav?.bindMenuActions === "function",
    main: typeof window.MLD?.main?.renderMain === "function"
      && typeof window.MLD?.main?.openAlbumPlan === "function"
      && typeof window.MLD?.main?.albumCardActions === "function"
      && typeof window.MLD?.main?.renderToolActions === "function"
      && typeof window.MLD?.main?.selectCurrentList === "function"
      && typeof window.MLD?.main?.renderMenu === "function"
      && typeof window.MLD?.main?.updateSelInfo === "function"
      && typeof window.MLD?.main?.albumStateTags === "function"
      && typeof window.MLD?.main?.batchFixSelected === "function"
      && typeof window.MLD?.main?.categoryCounts === "function"
      && typeof window.MLD?.main?.menuBtn === "function"
      && Array.isArray(window.MLD?.main?.MENU_TABS),
    actions: typeof window.MLD?.actions?.trackById === "function"
      && typeof window.MLD?.actions?.resolveAlbums === "function"
      && typeof window.MLD?.actions?.openVersions === "function"
      && typeof window.MLD?.actions?.versionListHtml === "function"
      && typeof window.MLD?.actions?.versionSearchHtml === "function"
      && typeof window.MLD?.actions?.unmatchAlbum === "function"
      && typeof window.MLD?.actions?.albumById === "function"
      && typeof window.MLD?.actions?.previewAlbumDownload === "function"
      && typeof window.MLD?.actions?.pickAlbumVersion === "function",
    downloadFlow: typeof window.MLD?.actions?.albumIsMatched === "function"
      && typeof window.MLD?.actions?.downloadAlbumFlow === "function"
      && typeof window.MLD?.actions?.applyLiveResolveItems === "function",
    downloadPreview: typeof window.MLD?.actions?.renderDownloadPreview === "function"
      && typeof window.MLD?.actions?.compareLyricLinesHTML === "function"
      && typeof window.MLD?.actions?.pvTrackMeta === "function",
    downloadActions: typeof window.MLD?.actions?.downloadAlbums === "function"
      && typeof window.MLD?.actions?.downloadTracks === "function"
      && typeof window.MLD?.actions?.fixAlbum === "function"
      && typeof window.MLD?.actions?.renameAudioTrack === "function",
    modalJobs: typeof window.MLD?.actions?.trackModalJob === "function"
      && typeof window.MLD?.actions?.cancelModalJobs === "function",
    events: ["main", "settings", "jobs"].every(k => typeof window.MLD?.events?.[k] === "function")
      && typeof window.MLD?.events?.bindToolEvents === "function",
    hooks: Array.isArray(window.MLD?.init?.hooks) ? window.MLD.init.hooks.length : -1,
    stateApi: typeof window.MLD?.stateApi?.saveMode === "function"
      && typeof window.MLD?.stateApi?.restoreMode === "function"
      && typeof window.MLD?.stateApi?.defaultsForMode === "function"
      && typeof window.MLD?.stateApi?.stateCheck === "function",
    themeApi: ["applyTheme", "setThemePref", "initTheme", "resolveTheme"]
      .every(k => typeof window.MLD?.core?.[k] === "function"),
  }));
  expect(loaded.dom).toBe(true);
  expect(loaded.net).toBe(true);
  expect(loaded.detail).toBe(true);
  expect(loaded.settings).toBe(true);
  expect(loaded.confirm).toBe(true);
  expect(loaded.modal).toBe(true);
  expect(loaded.candidates).toBe(true);
  expect(loaded.editor).toBe(true);
  expect(loaded.metaEditor).toBe(true);
  expect(loaded.lyricEditor).toBe(true);
  expect(loaded.playback).toBe(true);
  expect(loaded.library).toBe(true);
  expect(loaded.libraryLoad).toBe(true);
  expect(loaded.libraryStats).toBe(true);
  expect(loaded.libraryRows).toBe(true);
  expect(loaded.libraryRowShared).toBe(true);
  expect(loaded.libraryTrackStats).toBe(true);
  expect(loaded.libraryDirTracks).toBe(true);
  expect(loaded.detailPager).toBe(true);
  expect(loaded.tree).toBe(true);
  expect(loaded.jobs).toBe(true);
  expect(loaded.jobsDetail).toBe(true);
  expect(loaded.jobsStrip).toBe(true);
  expect(loaded.jobsModal).toBe(true);
  expect(loaded.tools).toBe(true);
  expect(loaded.toolsCategory).toBe(true);
  expect(loaded.toolsPages).toBe(true);
  expect(loaded.services).toBe(true);
  expect(loaded.servicesCookie).toBe(true);
  expect(loaded.servicesNet).toBe(true);
  expect(loaded.servicesCue).toBe(true);
  expect(loaded.helpers).toBe(true);
  expect(loaded.paging).toBe(true);
  expect(loaded.detailGrid).toBe(true);
  expect(loaded.detailCard).toBe(true);
  expect(loaded.detailPage).toBe(true);
  expect(loaded.time).toBe(true);
  expect(loaded.treePath).toBe(true);
  expect(loaded.settingsRefresh).toBe(true);
  expect(loaded.settingsDrawer).toBe(true);
  expect(loaded.settingsOpen).toBe(true);
  expect(loaded.settingsPanels).toBe(true);
  expect(loaded.settingsCache).toBe(true);
  expect(loaded.settingsAuto).toBe(true);
  expect(loaded.settingsNotify).toBe(true);
  expect(loaded.settingsProbe).toBe(true);
  expect(loaded.netUrl).toBe(true);
  expect(loaded.organize).toBe(true);
  expect(loaded.organizeRender).toBe(true);
  expect(loaded.organizeTags).toBe(true);
  expect(loaded.intake).toBe(true);
  expect(loaded.intakeRender).toBe(true);
  expect(loaded.intakeActions).toBe(true);
  expect(loaded.intakeTags).toBe(true);
  expect(loaded.intakeMark).toBe(true);
  expect(loaded.regions).toBe(true);
  expect(loaded.settingsPage).toBe(true);
  expect(loaded.about).toBe(true);
  expect(loaded.nav).toBe(true);
  expect(loaded.main).toBe(true);
  expect(loaded.actions).toBe(true);
  expect(loaded.downloadFlow).toBe(true);
  expect(loaded.downloadPreview).toBe(true);
  expect(loaded.downloadActions).toBe(true);
  expect(loaded.modalJobs).toBe(true);
  expect(loaded.events).toBe(true);
  expect(loaded.hooks).toBeGreaterThan(0);
  expect(loaded.stateApi).toBe(true);
  expect(loaded.themeApi).toBe(true);
});
