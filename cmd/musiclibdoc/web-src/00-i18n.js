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
