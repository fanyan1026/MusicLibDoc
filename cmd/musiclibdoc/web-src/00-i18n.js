/* 前端文案层：中文是源文案，英文按需在 I18N_TEXT.en 里补。
 * 迁移时优先把共享/动态文案写成 tr("中文 {变量}", {变量: ...})，
 * 页面专属长文案可以留在原处，按页面批次逐步迁。
 */
const I18N_LANG_KEY = "ld_lang";
const I18N_LANGS = { "zh-CN": "简体中文", en: "English" };

const I18N_TEXT = {
  "zh-CN": {},
  en: {
    "自动": "Auto",
    "跟随系统": "System",
    "浅色": "Light",
    "深色": "Dark",
    "外观 · {theme}": "Theme · {theme}",
    "·夜": " · Night",
    "·日": " · Day",
    "深色玻璃": "Dark glass",
    "浅色玻璃": "Light glass",
    "当前外观：{theme}（{mode}）": "Theme: {theme} ({mode})",
    "错误详情": "Error details",
    "警告详情": "Warning details",
    "提示详情": "Notice details",
    "错误": "Error",
    "警告": "Warning",
    "提示": "Notice",
    "内容较长，点击查看全文 ›": "Long message — click to view ›",
    "{n} 秒": "{n} s",
    "排队 {n}": "Queued {n}",
    "取消中": "Cancelling",
    "处理中": "Processing",
    "排队中": "Queued",
    "取消": "Cancel",
    "已请求取消": "Cancel requested",
    "扫描中…": "Scanning…",
    "扫描音乐库": "Scan library",
    "任务进行中…": "Task running…",
    "任务完成": "Task completed",
    "任务已取消": "Task cancelled",
    "任务失败": "Task failed",
    "已匹配 {ok} 张，{bad} 张未命中；未命中的保持未匹配，可手动选版本或按单曲补缺":
      "Matched {ok}, {bad} unmatched; unmatched items stay unmatched. Pick a version manually or fill gaps per track.",
    "已取消匹配（已匹配 {ok} 张已保存）：{msg}":
      "Matching cancelled ({ok} matched results saved): {msg}",
    "：{detail}": ": {detail}",
    "任务进度获取失败，任务可能仍在后台运行":
      "Failed to fetch job progress; the job may still be running in the background",
    "取消中…": "Cancelling…",
    "取消任务": "Cancel task",
    "已完成": "Done",
    "失败": "Failed",
    "已取消": "Cancelled",
    "正在取消…": "Cancelling…",
    "进行中": "Running",
    " · 前面还有 {n} 个任务": " · {n} jobs ahead",
    "复用 {n}": "Reused {n}",
    "重检 {n}": "Rechecked {n}",
    "新增 {n}": "Added {n}",
    "移除 {n}": "Removed {n}",
    "纯音乐 {n}": "Instrumental {n}",
    "封面落盘失败 {n}": "Cover write failed {n}",
    "目录读取失败 {n}": "Directory read failed {n}",
    "全量模式": "Full mode",
    "本次比对 {n}": "Compared {n}",
    "相似 {n}": "Similar {n}",
    "偏低 {n}": "Low confidence {n}",
    "疑似错配 {n}": "Possible mismatch {n}",
    "未核对 {n}": "Unchecked {n}",
    "沿用上次 {n}": "Reused previous {n}",
    "共 {n} 条": "{n} total",
    "{n} 线程": "{n} threads",
    "时间轴存疑 {n}": "Timeline doubt {n}",
    "整张对齐 {n}": "Album aligned {n}",
    "仅预检：没有写入任何文件（取消勾选「仅预检不写入」才会真正修改）":
      "Dry run: no files were written (uncheck “Dry run only” to apply changes)",
    "修复": "Fix",
    "存疑": "Doubt",
    "跳过": "Skipped",
    "下载完整清单": "Download full list",
    "读取失败目录（共 {n} 个{suffix}）": "Failed directories ({n}{suffix})",
    "，仅显示前 {n} 个": ", showing first {n}",
    "，点击展开完整清单": ", click to expand the full list",
    "可疑空根（共 {n} 个，旧记录已保留）": "Suspicious empty roots ({n}; old records kept)",
    "动作": "Action",
    "曲目": "Track",
    "结果": "Result",
    "第 {n} 位": "Position {n}",
    "任务": "Task",
    "状态": "Status",
    "阶段": "Stage",
    "进度": "Progress",
    "已用时间": "Elapsed",
    "任务类型": "Job type",
    "排队位置": "Queue position",
    "任务 ID": "Job ID",
    "任务详情": "Job details",
    "当前消息": "Current message",
    "结果汇总": "Result summary",
    " · {n} 项失败": " · {n} failed",
    "只重试失败项": "Retry failed only",
    "暂无结果汇总": "No result summary",
    "任务队列": "Job queue",
    "当前没有其他排队任务": "No other queued jobs",
    "运行日志（{n} 条）": "Logs ({n})",
    "暂无日志": "No logs",
    "原始汇总数据": "Raw summary data",
    "提交中…": "Submitting…",
    "后端没有返回任务 ID": "Backend did not return a job ID",
    "已提交失败项重试": "Failed-item retry submitted",
    "（重试失败项）": " (failed retry)",
    "{title}（重试失败项）": "{title} (failed retry)",
    "{source} · {score} 分": "{source} · {score} pts",
    "重试失败：{msg}": "Retry failed: {msg}",
    "任务完成回调失败": "Job completion callback failed",
    "任务失败回调失败": "Job failure callback failed",
  },
};

let i18nLang = null;

function normalizeLang(lang) {
  return I18N_LANGS[lang] ? lang : "zh-CN";
}

function currentLang() {
  if (i18nLang && I18N_LANGS[i18nLang]) return i18nLang;
  try {
    i18nLang = normalizeLang(localStorage.getItem(I18N_LANG_KEY) || "zh-CN");
  } catch (e) {
    i18nLang = "zh-CN";
  }
  return i18nLang;
}

function formatText(text, vars) {
  if (!vars) return text;
  return String(text).replace(/\{(\w+)\}/g, (m, k) => vars[k] == null ? m : String(vars[k]));
}

/* 以中文源文案为 key；没有对应 translation 时原样返回中文，便于渐进迁移。 */
function tr(text, vars) {
  const source = String(text == null ? "" : text);
  const lang = currentLang();
  const dict = I18N_TEXT[lang] || {};
  return formatText(dict[source] || source, vars);
}

/* 静态 HTML 的中文文本节点/标题占位文案。只翻译字典里存在的整段文本，
 * 不碰脚本、样式和 data 值，避免把歌手名/专辑名当成 UI 文案。
 */
function applyI18nDOM(root) {
  if (!root || !document.createTreeWalker) return;
  const lang = currentLang();
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent || /^(SCRIPT|STYLE|TEXTAREA)$/.test(parent.tagName)) return NodeFilter.FILTER_REJECT;
      return /[\u4e00-\u9fff]/.test(node.nodeValue || "") ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT;
    },
  });
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  nodes.forEach(node => {
    const raw = node.nodeValue || "";
    if (!node.__i18nSrc) node.__i18nSrc = raw.trim();
    const src = node.__i18nSrc;
    if (!src) return;
    const left = raw.match(/^\s*/)[0];
    const right = raw.match(/\s*$/)[0];
    const out = lang === "zh-CN" ? src : tr(src);
    if (out !== raw.trim()) node.nodeValue = left + out + right;
  });

  const attrs = ["title", "placeholder", "aria-label"];
  const els = root.querySelectorAll ? Array.from(root.querySelectorAll("*")) : [];
  els.forEach(el => {
    attrs.forEach(attr => {
      const raw = el.getAttribute(attr);
      if (!raw || !/[\u4e00-\u9fff]/.test(raw)) return;
      const key = "__i18n_" + attr.replace(/-/g, "_");
      if (!el[key]) el[key] = raw;
      const out = lang === "zh-CN" ? el[key] : tr(el[key]);
      if (out !== raw) el.setAttribute(attr, out);
    });
  });
}

function setLang(lang) {
  const next = normalizeLang(lang);
  try { localStorage.setItem(I18N_LANG_KEY, next); } catch (e) {}
  i18nLang = next;
  applyI18nDOM(document);
  document.dispatchEvent(new CustomEvent("ld:lang", { detail: { lang: next } }));
}
