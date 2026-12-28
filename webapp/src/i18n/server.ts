/**
 * 服务端动态文案适配层。
 *
 * 新接口统一使用「code + params」：错误码查 api.<code>，任务消息/日志查
 * job./joblog./autoscrape.<code>，审计动作查 audit./action.<code>。
 * 这里仍保留旧接口直接返回中文文本的兼容查表（enLegacyText）——只作为回退，
 * 新文案不要再往兼容词典里加。
 */
import { currentLang, formatText } from "./runtime";
import type { I18nVars } from "./runtime";
import { enApi } from "./messages/en/api";
import { enJobs } from "./messages/en/jobs";
import { enAudit } from "./messages/en/audit";
import { enServerMisc } from "./messages/en/serverMisc";
import { enLegacyText } from "./messages/en/legacyText";

type AnyRecord = Record<string, any>;

const SERVER_EN: Record<string, string> = {
  ...enApi,
  ...enJobs,
  ...enAudit,
  ...enServerMisc,
};

function serverTpl(key: string): string {
  return currentLang() === "en" ? SERVER_EN[key] || "" : "";
}

function legacyDict(): Record<string, string> {
  return currentLang() === "en" ? enLegacyText : {};
}

/* 旧接口中文文本兼容：精确查表 + 少量固定句式；新代码不要用它。 */
type TemplateEntry = { re: RegExp; names: string[]; key: string; literalLen: number };
let i18nTemplates: TemplateEntry[] | null = null;
function rebuildTemplates(): TemplateEntry[] {
  const dict = enLegacyText || {};
  const list: TemplateEntry[] = [];
  Object.keys(dict).forEach((k) => {
    if (!/\{\w+\}/.test(k) || k.length < 3) return;
    const parts = k.split(/\{(\w+)\}/);
    let re = "^";
    const names: string[] = [];
    for (let i = 0; i < parts.length; i++) {
      if (i % 2 === 0) re += parts[i].replace(/[.*+?^$()|[\]\\]/g, "\\$&");
      else {
        names.push(parts[i]);
        re += "([\\s\\S]*?)";
      }
    }
    re += "$";
    const literalLen = k.replace(/\{\w+\}/g, "").length;
    if (literalLen < 1) return;
    try {
      list.push({ re: new RegExp(re), names, key: k, literalLen });
    } catch (e) {}
  });
  list.sort((a, b) => b.literalLen - a.literalLen);
  return list;
}

const i18nLookupCache = new Map<string, string>();
const i18nLookupCacheMax = 500;
function i18nCacheSet(key: string, val: string): void {
  if (i18nLookupCache.has(key)) i18nLookupCache.delete(key);
  i18nLookupCache.set(key, val);
  while (i18nLookupCache.size > i18nLookupCacheMax) {
    const oldest = i18nLookupCache.keys().next().value;
    if (oldest === undefined) break;
    i18nLookupCache.delete(oldest);
  }
}

function trLookup(source: string, depth: number, allowTemplate = true): string {
  if (!source || !/[\u4e00-\u9fff]/.test(source)) return source;
  const cacheKey = (allowTemplate ? "t" : "e") + depth + "|" + source;
  const hit = i18nLookupCache.get(cacheKey);
  if (hit !== undefined) {
    i18nLookupCache.delete(cacheKey);
    i18nLookupCache.set(cacheKey, hit);
    return hit;
  }
  const dict = legacyDict();
  if (dict[source] != null) {
    i18nCacheSet(cacheKey, dict[source]);
    return dict[source];
  }
  let out = source;
  if (allowTemplate && depth < 5) {
    if (!i18nTemplates) i18nTemplates = rebuildTemplates();
    for (const tpl of i18nTemplates) {
      const m = source.match(tpl.re);
      if (!m) continue;
      const vars: Record<string, string> = {};
      for (let i = 0; i < tpl.names.length; i++) {
        vars[tpl.names[i]] = m[i + 1] == null ? "" : m[i + 1];
      }
      out = formatText(dict[tpl.key], vars);
      break;
    }
  }
  if (out === source && depth < 4 && /[；、]/.test(source)) {
    const parts = source.split(/([；、])/);
    let changed = false;
    const outParts = parts.map((part) => {
      if (part === "；" || part === "、" || !/[\u4e00-\u9fff]/.test(part)) return part;
      const sub = trLookup(part, depth + 1, allowTemplate);
      if (sub !== part) changed = true;
      return sub;
    });
    if (changed) out = outParts.join("").replace(/；/g, "; ").replace(/、/g, ", ");
  }
  i18nCacheSet(cacheKey, out);
  return out;
}

/** 动态/兼容文本翻译入口：仅用于旧接口文本、动态标签等无法静态化 key 的地方。 */
export function trText(text: unknown, vars?: I18nVars): string {
  const source = String(text == null ? "" : text);
  const lang = currentLang();
  if (lang === "zh-CN") return formatText(source, vars);
  const dict = legacyDict();
  if (dict[source] != null) return formatText(dict[source], vars);
  const out = trLookup(source, 0);
  return formatText(out === source ? source : out, vars);
}

/* 后端直接返回的中文提示：先按整段查表，再处理少数带变量的固定句式。 */
const I18N_SERVER_PATTERNS: Array<[RegExp, (m: RegExpMatchArray) => string]> = [
  [/^登录尝试过于频繁，请 (\d+) 秒后再试$/, (m) => trText("登录尝试过于频繁，请 {seconds} 秒后再试", { seconds: m[1] })],
  [/^预检（未写入）：(.+)$/, (m) => `Preview (not written): ${trServer(m[1])}`],
  [/^编码 (.+) → UTF-8，(\d+) 行$/, (m) => `Encoding ${m[1]} → UTF-8, ${m[2]} lines`],
  [/^时间轴清理：(\d+) → (\d+) 行$/, (m) => `Timeline cleanup: ${m[1]} → ${m[2]} lines`],
  [/^歌词改名 → (.+)（由 (.+) 配对）$/, (m) => `Lyrics renamed → ${m[1]} (paired from ${m[2]})`],
  [/^歌词改名 → (.+)（由 (.+) 改名）$/, (m) => `Lyrics renamed → ${m[1]} (from ${m[2]})`],
  [/^改用同名歌词「(.+)」（原文件保留）$/, (m) => `Using the same-name lyrics “${m[1]}” (original kept)`],
  [/^预检：将同步 LRC 抬头：ti=(.+) ar=(.+) al=(.+)（未写入）$/, (m) => `Preview: LRC header will be synced to ti=${m[1]} ar=${m[2]} al=${m[3]} (not written)`],
  [/^已同步 LRC 抬头：ti=(.+) ar=(.+) al=(.+)$/, (m) => `LRC header synced: ti=${m[1]} ar=${m[2]} al=${m[3]}`],
  [/^重新下载歌词 → (.+)（评分 (.+)，(.+)，(\d+) 行）$/, (m) => `Lyrics re-downloaded → ${m[1]} (score ${m[2]}, ${m[3]}, ${m[4]} lines)`],
  [/^音频重命名 → (.+)（歌词同步改名）$/, (m) => `Audio renamed → ${m[1]} (lyrics renamed too)`],
  [/^音频重命名 → (.+)（已改用同名歌词）$/, (m) => `Audio renamed → ${m[1]} (using same-name lyrics)`],
  [/^(.*) 按平台真实标签 → (.+)$/, (m) => `${m[1]} updated to platform tag: ${m[2]}`],
  [/^预检：将按平台真实标签把 (.+)「(.+)」→「(.+)」$/, (m) => `Preview: platform tag will change ${m[1]} “${m[2]}” → “${m[3]}”`],
  [/^预检：将把 (.+) 的 (\d+) 行歌词写成唯一的 LYRICS（同时清掉其它含 LYRIC 的字段）$/, (m) => `Preview: ${m[2]} lyric lines from ${m[1]} will be written as the only LYRICS (other LYRIC fields cleared)`],
  [/^内嵌歌词已统一为一份 LYRICS（(\d+) 行，其它歌词字段已清掉）$/, (m) => `Inline lyrics unified into one LYRICS (${m[1]} lines, other lyric fields cleared)`],
  [/^预检：将从内嵌（(.+)）导出 (\d+) 行到 (.+)$/, (m) => `Preview: export ${m[2]} lines from inline ${m[1]} to ${m[3]}`],
  [/^已导出内嵌歌词 → (.+)（(\d+) 行(.*)）$/, (m) => `Inline lyrics exported → ${m[1]} (${m[2]} lines${m[3]})`],
  [/^目标文件已存在：(.+)$/, (m) => `Target file already exists: ${m[1]}`],
  [/^规范歌词已不存在：(.+)$/, (m) => `The canonical lyrics no longer exist: ${m[1]}`],
  [/^疑似歌词文件已不存在：(.+)$/, (m) => `The likely lyrics file no longer exists: ${m[1]}`],
  [/^歌词文件不存在$/, () => "Lyrics file does not exist."],
  [/^没有找到疑似同名的孤立歌词$/, () => "No likely orphan lyrics with the same name were found."],
  [/^没有找到可改用的规范歌词$/, () => "No canonical lyrics are available to switch to."],
  [/^没有可整理的歌词文件$/, () => "No lyrics file is available to organize."],
  [/^没有可转换的歌词文件$/, () => "No lyrics file is available to convert."],
  [/^没有时间轴，无法清理，建议重新下载$/, () => "No timeline; cannot clean. Re-downloading is recommended."],
  [/^清理后没有剩下任何歌词行，已拒绝写回，请核对时长$/, () => "No lyric lines remain after cleanup; write refused. Check the track duration."],
  [/^清理后行数从 (\d+) 降到 (\d+)（不足一半），疑似时长异常，已拒绝写回；如确认要清理请先核对曲目时长$/, (m) => `Lyric lines dropped from ${m[1]} to ${m[2]} (less than half); write refused as the duration looks wrong. Check the track duration before forcing cleanup.`],
  [/^缺少音频标题标签，无法生成目标文件名$/, () => "The audio has no title tag, so the target filename cannot be generated."],
  [/^音频路径不在音乐目录内，已拒绝重命名$/, () => "The audio path is outside the music directory; rename refused."],
  [/^歌词路径不在音乐目录内，已拒绝重命名$/, () => "The lyrics path is outside the music directory; rename refused."],
  [/^路径不在音乐目录内，已拒绝操作$/, () => "The path is outside the music directory; operation refused."],
  [/^缺少可写入的标签字段$/, () => "No writable tag fields were provided."],
  [/^这张专辑还没有平台刮削的真实标签，请先点「刮削标签与封面」或手动选择专辑版本$/, () => "This album has no scraped platform tags yet. Scrape tags and cover first, or choose an album version manually."],
  [/^当前格式（(.+)）暂不支持写标签$/, (m) => `Writing tags is not supported for ${m[1]}.`],
  [/^当前格式（(.+)）暂不支持写内嵌歌词，可用「导出内嵌歌词为 .lrc」反向同步$/, (m) => `Writing inline lyrics is not supported for ${m[1]}; use “Export inline lyrics as .lrc” instead.`],
  [/^写入内嵌会替换音频里现有的歌词：需要先确认（overwrite）$/, () => "Writing inline lyrics replaces the lyrics already in the audio; confirmation (overwrite) is required."],
  [/^同名 .lrc 已存在：需要勾选确认覆盖（覆盖前会留底并读回校验，失败自动还原）$/, () => "A same-name .lrc already exists; confirm overwrite. A backup is kept and verified, with automatic restore on failure."],
  [/^音频里没有内嵌歌词$/, () => "The audio has no inline lyrics."],
  [/^没有可写回的外挂 .lrc$/, () => "No external .lrc is available to write back."],
  [/^候选歌词没有时间轴或有效歌词正文，已拒绝写入$/, () => "The candidate lyrics have no timeline or no valid lyrics text; write refused."],
  [/^歌词目标路径不在音乐目录内，已拒绝写入$/, () => "The lyrics target path is outside the music directory; write refused."],
  [/^平台没找到匹配度 ≥(\d+) 的歌词$/, (m) => `No platform lyrics reached the match threshold ≥${m[1]}.`],
  [/^复制歌词后读回校验失败，已放弃改名$/, () => "Verification failed after copying the lyrics; rename abandoned."],
  [/^歌词已复制到 (.+)，但删除原文件失败：(.+)$/, (m) => `Lyrics copied to ${m[1]}, but deleting the original failed: ${m[2]}`],
  [/^歌词改名失败（(.+)），音频已改名且回滚失败（(.+)），请手动检查$/, (m) => `Lyrics rename failed (${m[1]}), and the audio was renamed but rollback failed (${m[2]}). Check manually.`],
  [/^歌词改名失败，已回滚音频：(.+)$/, (m) => `Lyrics rename failed; the audio has been rolled back: ${m[1]}`],
  [/^音乐目录 (.+) 是 fnOS 存储池挂载根，扫描\/整理可能覆盖整个存储池；建议改填其中的音乐子目录$/, (m) => `Music folder ${m[1]} is an fnOS storage pool mount root; scanning or organizing may affect the whole pool. Choose a music subfolder instead.`],
  [/^音乐目录 (.+) 指向 fnOS 存储池挂载根 (.+)，扫描\/整理可能覆盖整个存储池；建议改填其中的音乐子目录$/, (m) => `Music folder ${m[1]} points to the fnOS storage pool mount root ${m[2]}; scanning or organizing may affect the whole pool. Choose a music subfolder instead.`],
  [/^软链白名单目录 (.+) 是 fnOS 存储池挂载根，可能放行整个存储池；建议改填其中的音乐子目录$/, (m) => `Symlink allowlist folder ${m[1]} is an fnOS storage pool mount root and may expose the whole pool. Choose a music subfolder instead.`],
  [/^软链白名单目录 (.+) 指向 fnOS 存储池挂载根 (.+)，可能放行整个存储池；建议改填其中的音乐子目录$/, (m) => `Symlink allowlist folder ${m[1]} points to the fnOS storage pool mount root ${m[2]} and may expose the whole pool. Choose a music subfolder instead.`],
];

export function trServer(text: unknown): string {
  const source = String(text == null ? "" : text);
  if (!source) return source;
  if (currentLang() === "zh-CN") return source;
  for (const [re, make] of I18N_SERVER_PATTERNS) {
    const m = source.match(re);
    if (m) return make(m);
  }
  return trLookup(source, 0, false);
}

/* 修复动作的 details 是多条消息用「；」拼起来的；逐段翻译后统一用英文分号。 */
export function trFixDetails(text: unknown): string {
  const source = String(text == null ? "" : text);
  if (!source) return source;
  if (currentLang() === "zh-CN") return source;
  return source.split("；").map((s) => trServer(s.trim())).join("; ");
}

/* 后端把底层错误拆成 detail_code 时，先按 detail.<code> 本地化再填模板；
   没有 code 的旧响应仍用 detail 原文，兼容不变。 */
export function trApiParams(params?: AnyRecord): AnyRecord {
  const p = Object.assign({}, params || {});
  const hasDetail = p.detail != null;
  const raw = hasDetail ? trServer(String(p.detail)) : "";
  const reason = p.detail_reason != null ? trServer(String(p.detail_reason)) : raw;
  p.detail_text = raw;
  p.detail_reason_text = reason;
  if (hasDetail) p.detail = raw;
  const code = String(p.detail_code || "");
  if (!code) return p;
  const key = "detail." + code;
  const fill = Object.assign({}, p, { detail: raw, detail_reason_text: reason });
  const tpl = serverTpl(key);
  p.detail_text = tpl ? formatText(tpl, fill) : raw;
  if (code === "internal_error" && raw && !/[\u4e00-\u9fff]/.test(raw)) {
    p.detail_text = raw;
  }
  // detail_code 单独出现时（例如只读访客的 viewerDetailParams 不传 detail），
  // 模板若需要 {detail} 也填入本地化的通用说明，避免把占位符原样漏给界面。
  if (hasDetail || tpl) p.detail = p.detail_text;
  return p;
}

/* 任务结果行优先按 reason_params/error_params 的明细码翻译；旧数据保留原文兼容。 */
export function trJobResult(item?: AnyRecord): string {
  if (!item) return "";
  const params = item.reason_params || item.error_params;
  const code = String(item.reason_code || item.error_code || "");
  if (code) return trApiItem({ code, params, message: item.error || item.reason || item.detail });
  if (params) {
    const translated = trApiParams(params);
    if (translated.detail_text) return translated.detail_text;
  }
  return trServer(item.error || item.reason || item.detail || "");
}

/* 扫描问题标签：label 由后端中文兜底，英文按 issue.code 查 issue.<code>。 */
export function trIssueLabel(item?: AnyRecord): string {
  if (!item) return "";
  const code = String(item.code || "");
  const key = code ? "issue." + code : "";
  if (key) {
    const hit = serverTpl(key);
    if (hit) return hit;
  }
  return trServer(item.label || code);
}

/* 平台槽位歌词的审核提示：新数据带 code/params，旧数据仍显示中文原文。 */
export function trLyricReview(track?: AnyRecord): string {
  if (!track) return "";
  const code = String(track.lyric_review_code || "");
  if (code) {
    const hit = serverTpl("issue." + code);
    if (hit) return formatText(hit, track.lyric_review_params || {});
  }
  return trServer(track.lyric_review || "");
}

/* 整理/改路径返回的执行说明：note_code / note_parts + 中文 note 兜底。 */
export function trOrganizeNote(d?: AnyRecord): string {
  if (!d) return "";
  if (Array.isArray(d.note_parts) && d.note_parts.length) {
    return d.note_parts
      .map((part) => {
        const key = "organize." + String(part.note_code || "");
        const merged = Object.assign({}, part, part.note_params || {});
        const hit = serverTpl(key);
        return hit ? formatText(hit, merged) : trServer(part.text || "");
      })
      .join(" ");
  }
  if (d.note_code) {
    const key = "organize." + d.note_code;
    const merged = Object.assign({}, d.note_params || {});
    const hit = serverTpl(key);
    if (hit) return formatText(hit, merged);
  }
  return trServer(d.note || "");
}

/* 入库响应里的降级告警：xxx_warning_code + xxx_warning_params，原文兜底。 */
export function trResponseWarning(d: AnyRecord | null | undefined, kind: string): string {
  if (!d) return "";
  const code = d[kind + "_warning_code"];
  if (code) {
    const key = "organize." + String(code);
    const hit = serverTpl(key);
    if (hit) return formatText(hit, d[kind + "_warning_params"] || {});
  }
  return trServer(d[kind + "_warning"] || "");
}

/* API 错误优先用 code + params 本地化；没有 code 时退回中文原文查表。 */
export function trApi(data?: AnyRecord): string {
  if (!data) return "";
  const code = String(data.code || "");
  if (code) {
    const hit = serverTpl("api." + code);
    if (hit) return formatText(hit, trApiParams(data.params));
  }
  return trServer(data.error || data.message || "");
}

/* 逐项错误（批量改标签、CUE 列表等）：item 里带 error_code / error_params。 */
export function trApiItem(item?: AnyRecord): string {
  if (!item) return "";
  const code = String(item.error_code || item.code || "");
  if (code) {
    const hit = serverTpl("api." + code);
    if (hit) return formatText(hit, trApiParams(item.error_params || item.params));
  }
  return trServer(item.error || item.message || "");
}

/* 从接口响应里取前 n 条逐项错误文案，优先结构化 error_items。 */
export function apiErrTexts(data: AnyRecord | null | undefined, n: number): string[] {
  const items = (data && data.error_items) || [];
  if (items.length) return items.slice(0, n).map(trApiItem);
  return ((data && (data.errors || data.failed)) || []).slice(0, n).map((s: unknown) => trServer(s));
}

/* 任务消息里的范围标签：后端只传 scope_code，前端按 scope.<code> 本地化。 */
export function trScope(params?: AnyRecord): string {
  const code = String((params && params.scope_code) || "");
  if (!code) return "";
  return formatText(serverTpl("scope." + code) || code, params || {});
}

/* 任务标题：动态标题（带计数）优先后端 title_code，静态标题仍按中文原文兼容查表。 */
export function trJobTitle(j?: AnyRecord): string {
  if (!j) return "";
  const code = String(j.title_code || "");
  if (code) {
    const tpl = serverTpl("job." + code);
    if (tpl) return formatText(tpl, trApiParams(j.title_params || {}));
  }
  return trText(j.title || "");
}

/* 自动刮削状态摘要：后端逐段给 code/params，旧配置只有中文 last_summary。 */
export function trAutoScrapeSummary(parts: unknown, fallback: unknown): string {
  const list = Array.isArray(parts) ? parts : [];
  const out: string[] = [];
  for (const p of list) {
    const code = String((p && p.code) || "");
    const msg = (p && p.message) || "";
    if (!code) {
      const t = trServer(msg);
      if (t) out.push(t);
      continue;
    }
    const tpl = serverTpl("autoscrape." + code) || serverTpl("job." + code);
    let params = trApiParams((p && p.params) || {});
    if (params.scope_code) params.scope = trScope(params);
    const text = tpl ? formatText(tpl, params) : trServer(msg);
    if (text) out.push(text);
  }
  if (out.length) return out.join(currentLang() === "en" ? "; " : "；");
  return trServer(fallback || "");
}

/* 任务消息优先用 message_code + message_params 本地化；没有 code 时回退中文原文。 */
export function trJobMessage(job?: AnyRecord): string {
  if (!job) return "";
  const code = String(job.message_code || "");
  if (code) {
    const tpl = serverTpl("job." + code);
    if (tpl) {
      let params = trApiParams(job.message_params);
      if (params.scope_code) params.scope = trScope(params);
      return formatText(tpl, params);
    }
  }
  return trServer(job.message || "");
}

/* 修复动作名：后端只传动作 code，前端按 action.<code> 本地化。 */
export function trAction(code: unknown): string {
  const key = String(code || "");
  if (!key) return "";
  return serverTpl("action." + key) || key;
}

/* 操作审计动作名：优先按 action_code 本地化，旧记录没有码时回退中文原文。 */
export function trAuditAction(code?: unknown, fallback?: unknown): string {
  const key = String(code || "");
  const fb = String(fallback || "");
  if (!key) return fb;
  return serverTpl("audit." + key) || fb || key;
}

/* 任务运行日志：固定提示和动态日志都走 joblog.<code> + 参数；没有 code 时回退中文原文。 */
export function trJobLog(log?: AnyRecord): string {
  if (!log) return "";
  const code = String(log.log_code || "");
  if (code) {
    const tpl = serverTpl("joblog." + code);
    if (tpl) {
      let params = trApiParams(log.log_params);
      if (params.action_code) {
        params = Object.assign({}, params, { action: trAction(params.action_code) });
      }
      if (Array.isArray(params.note_parts) && params.note_parts.length) {
        params = Object.assign({}, params, {
          note: params.note_parts
            .map((part: AnyRecord) => {
              const noteKey = "organize." + String(part.note_code || "");
              const merged = Object.assign({}, params, part);
              const hit = serverTpl(noteKey);
              return hit ? formatText(hit, merged) : trText(part.text || "");
            })
            .join(" "),
        });
      } else if (params.note_code) {
        const hit = serverTpl("organize." + params.note_code);
        if (hit) params = Object.assign({}, params, { note: formatText(hit, params) });
      } else if (params.note) {
        params = Object.assign({}, params, { note: trText(params.note) });
      }
      return formatText(tpl, params);
    }
  }
  return trServer(log.m || log.message || log.msg || "");
}