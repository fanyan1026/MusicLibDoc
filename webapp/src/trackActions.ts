/**
 * 单曲动作的统一入口：修复、写入内嵌歌词、导出 .lrc、人工标记、重命名音频。
 *
 * 目录页和专辑详情共用这一套，避免两处逻辑各写一遍、行为不一致。
 * 都是后台任务或轻量写接口，成功后由调用方决定刷新哪个数据源。
 */
import { post } from "./api/client";
import { t as tr } from "./i18n";
import { useAuth } from "./stores/auth";
import { useLibrary } from "./stores/library";
import { useStatus } from "./stores/status";
import { useUi } from "./stores/ui";
import type { Job, Track } from "./api/types";

type Row = Record<string, unknown>;
const s = (v: unknown) => (v == null ? "" : String(v));

/** 有同名 .lrc 才算「有歌词」：专辑详情接口不给 lrc_path，只给行数和文件名。 */
function hasLyric(t: Track): boolean {
  const rec = t as unknown as Row;
  return (t.lrc_lines || 0) > 0 || !!s(rec.lrc_path) || !!s(t.lrc_name);
}

function isFlagged(t: Track, flag: "perfect" | "instrumental" | "notbilingual"): boolean {
  const rec = t as unknown as Row;
  if (flag === "instrumental") return !!t.instrumental;
  return rec[flag] === true;
}

async function runJob(label: string, path: string, body: Row, ok?: string) {
  const j = await post<Job>(path, body);
  useUi.getState().toastOk(ok || `${label}：已提交，进度见任务条`);
  void useStatus.getState().refresh();
  return j;
}

/** 本地修复：只走 /api/fix 的常规动作（不改标签、不下载）。 */
async function fixTrack(t: Track) {
  try {
    await runJob("修复", "/api/fix", { ids: [t.id] }, "已提交单曲修复，进度见任务条");
  } catch (e) {
    useUi.getState().toastErr(`修复失败：${(e as Error).message}`);
  }
}

/** 写入音频内嵌歌词：写前会备份，写完读回校验。 */
async function writeInlineLyrics(t: Track) {
  const rec = t as unknown as Row;
  if (!(t.lrc_name || rec.lrc_path)) {
    useUi.getState().toastErr("这首没有同名 .lrc，先下载或导入一份再写入内嵌");
    return;
  }
  const hasInline = !!t.inline_key;
  const ok = window.confirm(
    tr("ui.track.content_current_same_lrc_backup", {
      first: hasInline ? tr("ui.track.inline_lyrics_existing") : tr("ui.track.inline_lyrics_none"),
      name: t.lrc_name || tr("ui.common.same_name_file"),
    }),
  );
  if (!ok) return;
  try {
    await runJob(
      "写入内嵌歌词",
      "/api/fix",
      { ids: [t.id], actions: ["write_inline_lyrics"], force_actions: ["write_inline_lyrics"], force: true, overwrite: true },
      "已提交：写入音频内嵌歌词",
    );
  } catch (e) {
    useUi.getState().toastErr(`写入内嵌失败：${(e as Error).message}`);
  }
}

/** 导出 .lrc：把音频里内嵌的歌词反向同步成同名 .lrc。 */
async function exportInlineLyrics(t: Track) {
  if (!t.inline_key) {
    useUi.getState().toastErr("这首音频里没有内嵌歌词，没有可导出的内容");
    return;
  }
  const existed = hasLyric(t);
  const ok = window.confirm(
    existed
      ? tr("ui.track.same_lrc_already_exists_continuing", { name: t.lrc_name || tr("ui.common.same_name_file") })
      : tr("ui.track.no_same_lrc_exists_new"),
  );
  if (!ok) return;
  try {
    await runJob("导出 .lrc", "/api/fix", { ids: [t.id], actions: ["export_inline_lyrics"], overwrite: true }, "已提交：内嵌歌词导出");
  } catch (e) {
    useUi.getState().toastErr(`导出失败：${(e as Error).message}`);
  }
}

/** 人工标记：perfect（已处理）/ instrumental（纯音乐）/ notbilingual（非双语）。 */
async function setTrackFlag(t: Track, flag: "perfect" | "instrumental" | "notbilingual", value: boolean) {
  try {
    await post("/api/track/flag", { id: t.id, flag, value });
    useUi.getState().toastOk(value ? "已标记" : "已取消标记");
    void useLibrary.getState().refresh();
  } catch (e) {
    useUi.getState().toastErr(`标记失败：${(e as Error).message}`);
  }
}

/** 批量人工标记：勾选多首时一次提交。 */
export async function flagBatch(ids: string[], flag: "perfect" | "instrumental" | "notbilingual", value: boolean) {
  if (!ids.length) {
    useUi.getState().toastWarn("先勾选曲目");
    return;
  }
  try {
    const r = await post<Row>("/api/track/flag-batch", { ids, flag, value });
    useUi.getState().toastOk(
      s(r.message) || tr(value ? "ui.track.marked_tracks" : "ui.track.unmarked_tracks", { n: ids.length }),
    );
    void useLibrary.getState().refresh();
  } catch (e) {
    useUi.getState().toastErr(`批量标记失败：${(e as Error).message}`);
  }
}

/** 重命名音频：按「音轨号 - 歌名 - 歌手」改名，受设置里的开关控制。 */
async function renameTrackAudio(t: Track) {
  const cfg = useLibrary.getState().config;
  if (!cfg || !cfg.rename_audio_with_lrc) {
    useUi.getState().toastErr("请先在设置面板开启「允许重命名音频文件」");
    return;
  }
  if (!t.tag_title) {
    useUi.getState().toastErr("这首没有音频标签标题，改名会得到空名字，先刮削标签");
    return;
  }
  try {
    await runJob("重命名音频", "/api/fix", { ids: [t.id], actions: ["rename_audio"] }, "已提交重命名音频");
  } catch (e) {
    useUi.getState().toastErr(`重命名失败：${(e as Error).message}`);
  }
}

/** 单曲刮削标签：只补元数据，不动歌词。 */
async function scrapeTrackTags(t: Track) {
  try {
    await runJob(
      "刮削标签",
      "/api/auto",
      { ids: [t.id], local_fix: false, download: false, tag_fix: true, album_match: true, instrumental: false, fill_meta: true },
      "已提交单曲刮削",
    );
  } catch (e) {
    useUi.getState().toastErr(`刮削失败：${(e as Error).message}`);
  }
}

/**
 * 「更多」里的动作清单：写盘类动作放在菜单里，行内只留高频按钮。
 * after 由调用方给，用来刷新当前视图（目录页重取曲目、专辑页重取详情）。
 */
export function trackMenuItems(
  t: Track,
  opts: { onOpenAlbum?: () => void; after?: () => void; onPreviewLyric?: () => void } = {},
): import("./components").MenuItem[] {
  // 后台任务的刷新统一由 status 任务完成后的失效推进（useLibrary.revision）；
  // 同步动作（人工标记）自己会刷新。这里提交后不再立刻 reload 旧数据。
  const wrap = (fn: () => Promise<void>) => () => void fn();
  const lyric = hasLyric(t);
  // 只读访客/权限未知时不展示任何写盘/改标签/标记入口；后端 RequireWrite 仍兜底。
  // 调用方（如专辑页）订阅 auth 状态，health 晚到时会重渲染并重新计算菜单。
  if (!useAuth.getState().canWrite()) {
    return [
      ...(opts.onPreviewLyric
        ? [{ label: "预览歌词", onSelect: opts.onPreviewLyric, hint: "只读：看歌词原文、编码与是否需要转码" }]
        : []),
      ...(t.album_id && opts.onOpenAlbum ? [{ label: "查看专辑", onSelect: opts.onOpenAlbum }] : []),
    ];
  }

  return [
    // 两个只读入口：先看歌词原文/编码，或查试听为什么放不出来，再决定要不要改。
    ...(opts.onPreviewLyric
      ? [{ label: "预览歌词", onSelect: opts.onPreviewLyric, hint: "只读：看歌词原文、编码与是否需要转码" }]
      : []),
    { label: "本地修复", onSelect: wrap(() => fixTrack(t)), hint: "按检测到的问题修标签/文件名/歌词结构，不下载" },
    {
      label: "写内嵌歌词",
      onSelect: wrap(() => writeInlineLyrics(t)),
      disabled: !lyric,
      hint: lyric ? "把同名 .lrc 写进音频，会先备份并确认" : "没有同名 .lrc，先下载或导入歌词",
      danger: true,
    },
    {
      label: "导出为 .lrc",
      onSelect: wrap(() => exportInlineLyrics(t)),
      disabled: !t.inline_key,
      hint: t.inline_key ? "把音频内嵌歌词导出成同名 .lrc" : "音频里没有内嵌歌词",
      danger: true,
    },
    {
      label: isFlagged(t, "instrumental") ? "取消纯音乐标记" : "标为纯音乐",
      onSelect: wrap(() => setTrackFlag(t, "instrumental", !isFlagged(t, "instrumental"))),
      hint: "纯音乐不算缺歌词，标记后不再报歌词问题",
    },
    {
      label: isFlagged(t, "perfect") ? "取消已处理标记" : "标为已处理",
      onSelect: wrap(() => setTrackFlag(t, "perfect", !isFlagged(t, "perfect"))),
      disabled: !lyric,
      hint: lyric ? "歌词不变就不再处理这首" : "没有歌词，先有歌词才能标已处理",
    },
    {
      label: isFlagged(t, "notbilingual") ? "取消非双语标记" : "标为非双语",
      onSelect: wrap(() => setTrackFlag(t, "notbilingual", !isFlagged(t, "notbilingual"))),
      disabled: !lyric,
      hint: lyric ? "中英同行不是译文时标记，不再报双语未整理" : "没有歌词，没有可标记的内容",
    },
    { label: "重命名音频", onSelect: wrap(() => renameTrackAudio(t)), hint: "按「音轨号 - 歌名 - 歌手」改名，需在设置里开启" },
    { label: "刮削标签", onSelect: wrap(() => scrapeTrackTags(t)), hint: "补专辑/艺人/封面等元数据" },
    ...(t.album_id && opts.onOpenAlbum ? [{ label: "查看专辑", onSelect: opts.onOpenAlbum }] : []),
  ];
}

