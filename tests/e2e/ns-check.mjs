import { expect } from "./fixtures.mjs";

/** 命名空间自检：MLD.<ns>.<member> 是否真的挂上。拼接产物与原生 ES module 形态共用同一份清单。 */
export async function assertNamespaces(page) {
  const loaded = await page.evaluate(() => ({
    dom: typeof window.MLD?.dom?.$ === "function",
    coreApi: typeof window.MLD?.core?.api === "function",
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
      && typeof window.MLD?.core?.fmtBytes === "function",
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
    netAliasGone: window.MLD?.net === undefined,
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
  expect(loaded.coreApi).toBe(true);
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
  expect(loaded.netAliasGone).toBe(true);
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
}
