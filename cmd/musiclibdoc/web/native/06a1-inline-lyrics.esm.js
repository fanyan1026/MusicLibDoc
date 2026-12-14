/* 原生 ES module 构建产物（源：web-src/06a1-inline-lyrics.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./06a-actions-core.esm.js";

/*
 * @export actions: inlineExport, inlineWrite
 * @import actions: dryRunNow, trackById, withDryRun
 * @import core: api, esc, toast
 * @import i18n: tr
 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { esc, api, toast } from "./01-core.esm.js";
const { tr } = MLD.i18n;import { trackById, dryRunNow, withDryRun } from "./06a-actions-core.esm.js";

/* 内嵌歌词的单曲动作：写入音频、导出为 .lrc。
   两者都必须走确认弹窗（属 manual 动作，不并入「修复」批量）。
   trackById / dryRunNow / withDryRun 来自 06a，加载早于本段。 */
export async function inlineWrite(tid) {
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
  MLD.cmd.run("ui.confirmDo", tr("写入音频内嵌歌词"),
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
        if (r && r.id) MLD.cmd.run("jobs.watch", r);
        toast(tr("已提交：写入音频内嵌歌词"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

export async function inlineExport(tid) {
  const t = trackById(tid);
  const hasLrc = !!(t.lrc_name || t.lrc_path);
  const dry = dryRunNow();
  MLD.cmd.run("ui.confirmDo", tr("内嵌歌词导出为 .lrc"),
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
        if (r && r.id) MLD.cmd.run("jobs.watch", r);
        toast(tr("已提交：内嵌歌词导出"), "ok");
      } catch (e) { toast(tr("提交失败：{error}", { error: e.message }), "err"); }
    });
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.actions = MLD.actions || {};
Object.assign(MLD.actions, { inlineExport, inlineWrite });
