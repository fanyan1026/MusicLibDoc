(function (MLD) {
const S = MLD.state;
const { $ } = MLD.dom;
const { esc, api, toast } = MLD.core;
const { tr, trServer, trApiItem } = MLD.i18n;
/* 动作基础层：曲目查找、内嵌歌词、标记、可修动作、dry-run、任务提交 */
function trackById(id) {
  for (const a of (S.lib.albums || [])) {
    const t = (a.tracks || []).find(x => x.id === id);
    if (t) return t;
  }
  return S.tracks[id] || { id };
}

async function inlineWrite(tid) {
  const t = trackById(tid);
  if (!t) return;
  if (!(t.lrc_name || t.lrc_path)) {
    toast(tr("这首没有同名 .lrc，没有可写入的歌词：先下载或导入一份 .lrc"), "err");
    return;
  }
  if (t.tag_writable === false) {
    toast(tr("这个音频格式暂不支持写入内嵌歌词（支持 FLAC / MP3），可以改用「导出 lrc」反向同步"), "err");
    return;
  }
  const dry = dryRunNow();
  const hasInline = !!t.inline_key || (t.issues || []).some(i => i.code === "inline_mismatch");
  MLD.ui.confirmDo(tr("写入音频内嵌歌词"),
    `${hasInline ? tr("音频<b>已有内嵌歌词</b>，本次会替换它。") : tr("音频<b>目前没有内嵌歌词</b>，本次会新写入一份。")}<br>
     ${tr("写入内容 = 当前同名 .lrc（{name}）：所有键名里带 LYRIC 的字段（LYRICS、LYRIC、UNSYNCEDLYRICS、SYNCEDLYRICS、自定义 LYRICS-* 等）全部清掉，最后只保留一份 LYRICS。作词人 LYRICIST 属于人员信息，会保留。", { name: `<code>${esc(t.lrc_name || "")}</code>` })}<br>
     ${tr("写入前会先在原目录留底，写完读回校验，校验不过自动还原；写入中途中断不会写坏原文件，通过后留底即删。")}<br>
     ${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检，不会真的写入。")}</span>` : ""}`,
    tr("确认写入"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["write_inline_lyrics"],
            force_actions: ["write_inline_lyrics"], force: true,
            overwrite: true, title: tr("写入音频内嵌歌词") })),
        });
        if (r && r.id) MLD.jobs.watchJob(r);
        toast(tr("已提交：写入音频内嵌歌词"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

async function inlineExport(tid) {
  const t = trackById(tid);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const dry = dryRunNow();
  MLD.ui.confirmDo(tr("内嵌歌词导出为 .lrc"),
    `${tr("将把音频里内嵌的歌词导出成与音频同名的 .lrc。")}
     ${hasLrc ? `<br><strong style="color:var(--amber)">${tr("同名 .lrc「{name}」已存在，继续会覆盖它", { name: esc(t.lrc_name || "") })}</strong>${tr("（覆盖前自动备份原文件）。")}`
             : `<br>${tr("当前没有同名 .lrc，会新建一份。")}`}
     <br>${dry ? `<span style="color:var(--amber)">${tr("注意：当前勾选了「仅预检不写入」，本次只会预检。")}</span>` : ""}`,
    hasLrc ? tr("确认覆盖并导出") : tr("确认导出"), async () => {
      try {
        const r = await api("/api/fix", {
          method: "POST",
          body: JSON.stringify(withDryRun({ ids: [tid], actions: ["export_inline_lyrics"],
            overwrite: true, title: tr("内嵌歌词导出") })),
        });
        if (r && r.id) MLD.jobs.watchJob(r);
        toast(tr("已提交：内嵌歌词导出"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

async function flagTrack(id, flag, value) {
  try {
    const r = await api("/api/track/flag", {
      method: "POST", body: JSON.stringify(withDryRun({ id, flag, value }))
    });
    toast(r.message_code
      ? trApiItem({ code: r.message_code, params: r.message_params, message: r.message })
      : (trServer(r.message) || tr("已更新标记")), "ok");
    if (r.track) MLD.main.patchLocalTrack(r.track);
    if (S.view === "detail") MLD.detail.renderDetail();
    MLD.main.renderMain();
    MLD.settings.refreshData();
  } catch (e) {
    toast(tr("标记失败：{error}", { error: e.message }), "err");
  }
}

function localActionsFor(track) {
  const acts = new Set();
  // 「修复」只做本地确定性改动：下载/替换歌词属于下载确认流程，不能混进来。
  // manual 的问题（内嵌写入 / 内嵌导出）也不进「修复」，必须单独确认。
  (track.issues || []).forEach(i => {
    if (!i.fix || i.manual) return;
    if (i.fix === "download_lyric" || i.fix === "replace_lyric") return;
    acts.add(i.fix);
  });
  if (!S.config.rename_audio_with_lrc) acts.delete("rename_audio");
  return Array.from(acts);
}

function hasFixable(track) {
  // 「重命名音频」开关没开时不算可修复：后端本来就会跳过它，
  // 按钮却还能点，点了只会在明细里留一条 skipped，很容易让人以为点了没生效。
  // manual 的内嵌动作也不进这里：它们有独立按钮，要单独确认。
  return (track.issues || []).some(i => i.fix && i.fix !== "download_lyric" && i.fix !== "replace_lyric" && !i.manual
    && !(i.fix === "rename_audio" && !S.config.rename_audio_with_lrc));
}

function dryRunNow() {
  // 以页面勾选框为准：以前任务只读 S.dryRun，勾选/取消的事件一旦没同步，
  // 就会出现「没勾选仅预检、结果却还是仅预检没写入」。
  const el = $("#dryRun");
  return el ? !!el.checked : !!S.dryRun;
}

function withDryRun(body) {
  // 必须显式传：后端 /api/fix 等接口默认是预检，
  // 以前不勾「仅预检不写入」时不带这个字段 → 后端按预检跑，界面却提示修复成功。
  body.dry_run = dryRunNow();
  // 所有写歌词的接口统一带上当前简繁/中英/抬头设置，避免手动与自动各走一套。
  if (S.zhMode) body.zh = S.zhMode;
  if (S.bi) body.bi = S.bi;
  if (!("fill_meta" in body)) body.fill_meta = true;
  return body;
}

// 任务条已经嵌进正文（不再是底部浮层），正文不再需要为它预留高度。
function syncJobbarSpace() {
  document.documentElement.style.setProperty("--jobbar-h", "0px");
}

async function startJob(promise, desc, onDone) {
  try {
    const job = await promise;
    if (job && job.id) MLD.jobs.watchJob(job, false, onDone);
    return job;
  } catch (e) {
    toast(tr("{desc}：{error}", { desc, error: e.message }), "err");
  }
}

// 查询类任务（候选/专辑版本/下载预览）提交后秒回，结果放在 job.summary。
// 这个函数提交任务、等它跑到终态，再把 summary 交给调用方渲染弹窗。
// 与通用的 watchJob 不同：它返回 Promise，便于沿用原有的 async/await 渲染流程。
function runQueryJob(promise, desc, request) {
  return new Promise((resolve) => {
    promise.then(job => {
      if (!job || !job.id) return resolve({ __error__: tr("{desc}：任务未创建", { desc }) });
      // 弹窗在任务创建前就已关闭：立刻取消，别让任务条空转。
      if (request && !MLD.ui.isCurrentModalRequest(request)) {
        api("/api/job/cancel", { method: "POST", body: JSON.stringify({ id: job.id }) }).catch(() => {});
        return resolve({ __error__: tr("任务已取消") });
      }
      MLD.actions.trackModalJob(request, job.id);
      MLD.jobs.watchJob(job, true, (j) => {
        if (j.status === "error") {
          const logs = j.logs || [];
          const last = [...logs].reverse().find(l => l.level === "error" || l.l === "error");
          resolve({ __error__: tr((last && (last.m || last.message || last.msg)) || j.stage || j.message || tr("{desc}：任务失败", { desc })) });
        } else if (j.status === "cancelled") {
          resolve({ __error__: tr("任务已取消") });
        } else {
          resolve(j.summary || {});
        }
      });
    }).catch(e => resolve({ __error__: tr("{desc}：{error}", { desc, error: e.message }) }));
  });
}

/* 过渡层：函数仍保留顶层声明，旧调用可直接使用；新调用走 MLD.actions。 */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { trackById, inlineWrite, inlineExport, flagTrack, localActionsFor, hasFixable, dryRunNow, withDryRun, syncJobbarSpace, startJob, runQueryJob });
})(window.MLD = window.MLD || {});
