/* 顶部“更多工具”菜单动作：从 10-init.js 拆出的导航模块。
 * 只暴露 MLD.nav.bindMenuActions，事件绑定细节留在模块内部。 */
(function (MLD) {
  const { $ } = MLD.dom;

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


  MLD.nav = { bindMenuActions };
})(window.MLD = window.MLD || {});
