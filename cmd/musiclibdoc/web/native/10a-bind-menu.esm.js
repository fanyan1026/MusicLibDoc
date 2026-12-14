/* 原生 ES module 构建产物（源：web-src/10a-bind-menu.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./03-dir-tree.esm.js";
import "./03a-dir-tags.esm.js";
import "./04a-selection.esm.js";
import "./04c-album-actions.esm.js";
import "./04c1-fix-actions.esm.js";
import "./04d1-tool-actions.esm.js";
import "./05a-album-grid.esm.js";
import "./06b2-download-fix-actions.esm.js";
import "./06c-actions-album.esm.js";
import "./06d-actions-auto.esm.js";

/* 顶部“更多工具”菜单动作：从 10-init.js 拆出的导航模块。
 * 只暴露 MLD.nav.bindMenuActions，事件绑定细节留在模块内部。
 * @export nav: bindMenuActions
 * @import actions: autoProcessAlbums, batchFixAlbums, batchFixTracks, downloadAlbums, downloadTracks, matchAlbums, scrapeAlbumTags, scrapeTrackTags, verifyContent
 * @import core: toast
 * @import detail: viewAlbums
 * @import dom: $
 * @import i18n: tr
 * @import main: albumScopeIds, batchFixSelected, flagTracks, markAlbums, selectCurrentList, selectedTrackIds
 * @import tree: openDirTagsEditor, selectedTracksInDir

 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @import cmd: run
 */
import { $ } from "./01-core.esm.js";
import { toast } from "./01-core.esm.js";
const { tr } = MLD.i18n;const S = MLD.state;

/* ---------------- 菜单动作 ---------------- */
export function bindMenuActions() {
  const box = $("#toolActions");
  if (!box) return;
  box.addEventListener("click", async e => {
    const b = e.target.closest("[data-mact]");
    if (!b || b.disabled) return;
    const act = b.getAttribute("data-mact");
    const aids = MLD.main.albumScopeIds();
    const tids = MLD.main.selectedTrackIds();
    try {
      switch (act) {
        case "sel_all": MLD.main.selectCurrentList(true); break;
        case "sel_none": MLD.main.selectCurrentList(false); break;
        case "dir_edittags":
          if (!S.dirFilter) return toast(tr("请先在左侧选一个目录"), "err");
          if (!MLD.tree.selectedTracksInDir(S.dirFilter).length) return toast(tr("请先在右侧勾选要修改的曲目"), "err");
          MLD.tree.openDirTagsEditor(S.dirFilter); break;
        case "album_verify":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.verifyContent(aids); break;
        case "album_plan":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.autoProcessAlbums(aids, tr("整理所选（{n} 张）", { n: aids.length })); break;
        case "album_auto":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.autoProcessAlbums(aids); break;
        case "album_match":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          MLD.actions.matchAlbums(aids); break;
        case "album_autoresolve": {
          const list = aids.length ? aids : MLD.detail.viewAlbums().map(a => a.id);
          if (!list.length) return toast(tr("当前没有可自动匹配的专辑"), "err");
          await MLD.cmd.run("actions.resolveAlbums", list, true);
          break;
        }
        case "album_download":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.downloadAlbums(aids); break;
        case "album_resolve":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          MLD.cmd.run("actions.resolveAlbums", aids, true); break;
        case "album_tag":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.scrapeAlbumTags(aids); break;
        case "album_redownload":
          if (!aids.length) return toast(tr("先勾选专辑"), "err");
          await MLD.actions.downloadAlbums(aids, true); break;
        case "album_mark":
          await MLD.main.markAlbums(aids, "perfect", true); break;
        case "album_fix":
          await MLD.actions.batchFixAlbums(aids); break;
        case "track_download":
          await MLD.actions.downloadTracks(tids); break;
        case "track_tag":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          await MLD.actions.scrapeTrackTags(tids); break;
        case "track_quick_severe":
          await MLD.main.batchFixSelected("high"); break;
        case "track_quick_warn":
          await MLD.main.batchFixSelected("warn"); break;
        case "track_mark":
        case "track_perfect":
          if (!tids.length) return toast(tr("先勾选曲目"), "err");
          MLD.cmd.run("ui.confirmDo", tr("跳过并锁定"), tr("将把选中的 {n} 首标为「已处理」。歌词文件不会被修改，之后不会反复提示这些问题。", { n: tids.length }), tr("确认锁定"), () => MLD.main.flagTracks(tids, "perfect", true));
          break;
        case "track_inst":
          await MLD.main.flagTracks(tids, "instrumental", true); break;
        case "track_clear":
          await MLD.main.flagTracks(tids, "clear", false); break;
        case "track_bilingual":
          await MLD.actions.batchFixTracks(["merge_bilingual"]); break;
        case "track_quickfix":
          await MLD.actions.batchFixTracks([]); break;
        case "track_verify":
          await MLD.actions.verifyContent([], tids); break;
      }
    } catch (err) {
      toast(tr("操作失败：{error}", { error: err.message }), "err");
    }
  });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.nav = MLD.nav || {};
Object.assign(MLD.nav, { bindMenuActions });
