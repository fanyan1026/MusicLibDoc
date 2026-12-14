/* 原生 ES module 构建产物（源：web-src/07a-candidates.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";
import "./07-modal.esm.js";
import "./07a1-candidate-cards.esm.js";

/*
 * @export ui: openCandidates
 * @import actions: runQueryJob, startJob, withDryRun
 * @import core: esc, toast
 * @import dom: $, $$
 * @import i18n: apiErrTexts, tr, trApiItem, trServer
 * @import net: api

 * @import ui: candidateCardsHtml, candidateSearchBar, hideModal, isCurrentModalRequest, showModal
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

const { apiErrTexts, tr, trApiItem, trServer } = MLD.i18n;import { $, $$, esc, toast } from "./01-core.esm.js";
import { runQueryJob, startJob, withDryRun } from "./06a-actions-core.esm.js";
import { hideModal, isCurrentModalRequest, showModal } from "./07-modal.esm.js";

const S = MLD.state;

// 手动查询条与候选卡片模板在 07a1 里（加载晚于本段，运行时取）。
const candidateSearchBar = (...a) => MLD.ui.candidateSearchBar(...a);
const candidateCardsHtml = (...a) => MLD.ui.candidateCardsHtml(...a);

export async function openCandidates(trackId, opts) {
  const t = S.tracks[trackId];
  const q2 = opts || {};
  const request = showModal(tr("智能匹配歌词"), (t ? `${t.artist} - ${t.title}` : ""), `<div class="empty"><span class="spin"></span>${tr("正在多源检索并评估歌词质量…")}</div>`);
  const qs = ["track_id=" + encodeURIComponent(trackId)];
  ["title", "artist", "album"].forEach(k => { if (q2[k]) qs.push(k + "=" + encodeURIComponent(q2[k])); });
  try {
    // 多源检索改为后台任务，避免网关 504；结果从 job.summary 取回。
    const d = await runQueryJob(MLD.net.api("/api/candidates?" + qs.join("&")), tr("检索歌词候选"), request);
    if (!isCurrentModalRequest(request)) return;
    if (d.__error__) {
      const qFail = d.query || {};
      $("#modalBody").innerHTML = candidateSearchBar(t, {
        title: q2.title || qFail.title,
        artist: q2.artist || qFail.artist,
        album: q2.album || qFail.album,
      }) + `<div class="empty">${tr("检索失败：{error}", { error: esc(d.__error__) })}</div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    const list = Array.isArray(d.candidates) ? d.candidates : [];
    // 后端已用文件真实标签纠正搜索词（库里的 artist/album 可能是目录名兜底值），
    // 用它回填搜索框，否则框里显示的还是错的目录名。用户手动改过的值仍优先。
    const qShow = d.query || {};
    const bar = candidateSearchBar(t, {
      title: q2.title || qShow.title,
      artist: q2.artist || qShow.artist,
      album: q2.album || qShow.album,
    },
      tr("已找到 {n} 个可下载候选，按综合分排序。歌名/标签不对？手动写个名字再搜一次（留空 = 用文件标签，回车即查）。", { n: list.length }));
    if (!list.length) {
      $("#modalBody").innerHTML = bar + `<div class="empty">${tr("没有找到候选")}${d.errors && d.errors.length ? "<br><small>" + esc(apiErrTexts(d, 10).join("; ")) + "</small>" : ""}<br><small>${tr("如果这首本来就是纯音乐，直接在曲目行点「标纯音乐」即可。")}</small></div>`;
      bindCandidateSearch(trackId, q2);
      return;
    }
    $("#modalBody").innerHTML = bar + candidateCardsHtml(list) + (d.errors && d.errors.length ? `<div class="hint">${tr("部分源不可用：{errors}", { errors: esc(apiErrTexts(d, 10).join("; ")) })}</div>` : "");

    bindCandidateSearch(trackId, opts);
    $$("#modalBody [data-toggle]").forEach(btn => btn.addEventListener("click", () => {
      const i = +btn.getAttribute("data-toggle");
      const box = btn.closest(".cand").querySelector(".preview");
      const full = list[i].preview || "";
      if (box.dataset.full) { box.textContent = full.split("\n").slice(0, 12).join("\n"); box.dataset.full = ""; btn.textContent = tr("展开全文"); }
      else { box.textContent = full; box.dataset.full = "1"; btn.textContent = tr("收起"); }
    }));
    $$("#modalBody [data-inst]").forEach(btn => btn.addEventListener("click", async () => {
      $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = true);
      btn.textContent = tr("处理中…");
      try {
        const r = await MLD.net.api("/api/track/flag", {
          method: "POST", body: JSON.stringify({ id: trackId, flag: "instrumental", value: true })
        });
        toast(r.message_code
          ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
          : (trServer(r.message) || tr("已标记纯音乐")), "ok");
        if (isCurrentModalRequest(request)) hideModal();
        await MLD.cmd.run("settings.refreshData");
      } catch (e) {
        toast(tr("标记失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use], #modalBody [data-inst]").forEach(b => b.disabled = false);
        btn.textContent = tr("这是纯音乐");
      }
    }));
    $$("#modalBody [data-use]").forEach(btn => btn.addEventListener("click", async () => {
      const c = list[+btn.getAttribute("data-use")];
      if (!c) return toast(tr("候选已经失效，请重新检索"), "err");
      $$("#modalBody [data-use]").forEach(b => b.disabled = true);
      const oldText = btn.textContent;
      btn.textContent = tr("写入中…");
      try {
        const job = await startJob(MLD.net.api("/api/candidates/save", {
          method: "POST",
          body: JSON.stringify(withDryRun({
            track_id: trackId,
            choice: { source: c.source, id: c.id, title: c.title, artist: c.artist, score: c.final_score, text: c.text || "" },
          })),
        }), tr("写入歌词"));
        if (!isCurrentModalRequest(request)) return;
        if (job) hideModal();
        else {
          $$("#modalBody [data-use]").forEach(b => b.disabled = false);
          btn.textContent = oldText;
        }
      } catch (e) {
        toast(tr("写入失败：{error}", { error: e.message }), "err");
        if (!isCurrentModalRequest(request)) return;
        $$("#modalBody [data-use]").forEach(b => b.disabled = false);
        btn.textContent = oldText;
      }
    }));
  } catch (e) {
    if (!isCurrentModalRequest(request)) return;
    $("#modalBody").innerHTML = candidateSearchBar(t, q2) +
      `<div class="empty">${tr("检索失败：{error}", { error: esc(e.message) })}</div>`;
    bindCandidateSearch(trackId, q2);
  }
}

/* 单曲候选弹窗里的手动查询：改歌名/歌手/专辑后重搜 */
function bindCandidateSearch(trackId, opts) {
  const go = $("#mCGo");
  if (!go) return;
  const fire = () => {
    const title = ($("#mCName") && $("#mCName").value || "").trim();
    const artist = ($("#mCArtist") && $("#mCArtist").value || "").trim();
    const album = ($("#mCAlbum") && $("#mCAlbum").value || "").trim();
    if (!title && !artist) return toast(tr("先填一个歌名或歌手"), "err");
    openCandidates(trackId, { title, artist, album });
  };
  go.addEventListener("click", fire);
  ["mCName", "mCArtist", "mCAlbum"].forEach(id => {
    const el = $("#" + id);
    if (el) el.addEventListener("keydown", ev => { if (ev.key === "Enter") fire(); });
  });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { openCandidates });
