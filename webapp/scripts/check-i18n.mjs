#!/usr/bin/env node
/**
 * 前端 i18n 门禁（TypeScript AST 版）。
 *
 * 只做可机械判定的事，不评判文案好坏：
 *   1. 词典自身：key 唯一、前缀规范、中英 UI 词典 key/占位符一一对应、英文值不残留中文；
 *   2. 组件里的 t()：首参是模板字符串、拼接或 new 表达式直接拒绝；字面量 key 必须存在于
 *      词典且带齐占位符变量，动态标识符/属性/条件表达式由 TS MessageKey 类型约束
 *      （门禁不校验其 vars，避免误伤动态 t() 调用）；
 *   3. 兼容边界：__t/trText/toastXxx/setPreview/setDone/confirm 首参里的中文字面量
 *      必须在 enLegacyText 里有原文或等价的 {var} 模板兜底（测试文件跳过快照文案）；
 *   4. 后端审计动作码 ↔ audit.<code> 双向一致（位置式 {"中文", "code"} 与命名式 Code: "code" 都提取）；
 *   5. 后端错误码（WriteErrC 第 3 参、WriteErrE 第 4 参、NewAppError 第 1 参、
 *      httpapi 里 errorResponse 字面量的 Code 字段）↔ api.<code> 双向一致，
 *      且 api 词条在 Go/前端源码里确实被引用；
 *   6. Go 调用里 WriteErrC 的静态 params 字面量必须提供英文模板所需的占位符；
 *      WriteErrE 的 fallback 模板只允许 detail 系列占位符；
 *   7. UI 词典每个 key 必须在 webapp/src 非 i18n 源码（含测试）里被字符串字面量引用，
 *      防止残留死词条。
 */
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const WEB = path.join(ROOT, "webapp", "src");
const I18N = path.join(WEB, "i18n");
const MSG = path.join(I18N, "messages");
const ZH_RE = /[\u4e00-\u9fff]/;

/** 英文 UI 词典中允许保留中文的 key，必须逐条说明理由。 */
const ZH_INTENTIONAL_UI = new Map([
  ["ui.common.text", "语言切换菜单里的语言自称：简体中文"],
  ["ui.login.sudo_chmod_r_o_rx", "排障命令中的真实音乐目录名，复制即可在用户环境使用"],
]);

/**
 * 文案本身在教用户写模板占位符（例如“支持 {artist} {album} 等占位符”），
 * 这些花括号是字面示例而不是插值变量，调用时不传 vars，运行时原样保留。
 */
const LITERAL_PLACEHOLDER_UI = new Set([
  "ui.settings_section_organize.supports_placeholders_like_choosing_style",
]);

const problems = [];
const counts = { files: 0, uiCalls: 0, compatCalls: 0 };

function rel(file) {
  return path.relative(ROOT, file).split(path.sep).join("/");
}

function scriptKind(file) {
  if (file.endsWith(".tsx")) return ts.ScriptKind.TSX;
  if (file.endsWith(".jsx")) return ts.ScriptKind.JSX;
  if (file.endsWith(".js") || file.endsWith(".mjs")) return ts.ScriptKind.JS;
  return ts.ScriptKind.TS;
}

function parseFile(file) {
  const text = fs.readFileSync(file, "utf8");
  return ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, scriptKind(file));
}

function loc(sf, node) {
  const { line, character } = sf.getLineAndCharacterOfPosition(node.getStart(sf));
  return `${rel(sf.fileName)}:${line + 1}:${character + 1}`;
}

function fail(locText, msg) {
  problems.push(`${locText} ${msg}`);
}

function unwrap(node) {
  let cur = node;
  while (cur) {
    if (ts.isParenthesizedExpression(cur)) cur = cur.expression;
    else if (ts.isAsExpression(cur)) cur = cur.expression;
    else if (ts.isTypeAssertionExpression(cur)) cur = cur.expression;
    else if (ts.isSatisfiesExpression?.(cur)) cur = cur.expression;
    else break;
  }
  return cur;
}

function stringValue(node) {
  const n = unwrap(node);
  if (!n) return null;
  if (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) return n.text;
  return null;
}

function propertyName(name) {
  if (ts.isStringLiteral(name) || ts.isIdentifier(name) || ts.isNumericLiteral(name)) return name.text;
  if (ts.isComputedPropertyName(name)) {
    const v = stringValue(name.expression);
    if (v != null) return v;
  }
  return null;
}

/** 读取 `export const <name> = { ... }` 的字符串字典，支持 as const / 类型标注。 */
function readDict(file, exportName) {
  if (!fs.existsSync(file)) {
    problems.push(`找不到词典文件：${rel(file)}`);
    return new Map();
  }
  const sf = parseFile(file);
  let literal = null;
  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    if (!stmt.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || decl.name.text !== exportName) continue;
      let init = unwrap(decl.initializer);
      if (init && ts.isObjectLiteralExpression(init)) literal = init;
    }
  }
  if (!literal) {
    problems.push(`${rel(file)} 找不到对象字典 export const ${exportName}`);
    return new Map();
  }
  const entries = new Map();
  for (const prop of literal.properties) {
    if (ts.isSpreadAssignment(prop)) {
      fail(loc(sf, prop), `词典导出 ${exportName} 不支持展开语法，门禁需要可静态读取的完整字面量`);
      continue;
    }
    if (!ts.isPropertyAssignment(prop)) {
      fail(loc(sf, prop), `词典导出 ${exportName} 只能包含 "key": "value" 字面量`);
      continue;
    }
    const key = propertyName(prop.name);
    const value = stringValue(prop.initializer);
    if (key == null || value == null) {
      fail(loc(sf, prop), `词典导出 ${exportName} 的条目必须是字符串字面量`);
      continue;
    }
    if (entries.has(key)) {
      fail(loc(sf, prop), `词典 key 重复：${key}`);
      continue;
    }
    entries.set(key, { value, loc: loc(sf, prop) });
  }
  return entries;
}

function placeholders(str) {
  const out = [];
  for (const m of str.matchAll(/\{([A-Za-z_]\w*)\}/g)) out.push(m[1]);
  return [...new Set(out)].sort();
}

function braceTokens(str) {
  const out = [];
  for (const m of str.matchAll(/\{([^{}]*)\}/g)) out.push(m[1]);
  return out;
}

function checkPlaceholderSyntax(dict, name, allowBareBraces = false) {
  for (const [key, { value, loc: at }] of dict) {
    if (!allowBareBraces) {
      for (const token of braceTokens(value)) {
        if (!/^[A-Za-z_]\w*$/.test(token)) {
          fail(at, `${name} 的占位符 {${token}} 不合法（只允许 {name} 形式）`);
        }
      }
    }
    if (/\{|\}/.test(value) && placeholderBalanceOk(value) === false) {
      fail(at, `${name} 的 value 花括号不成对`);
    }
  }
}

function placeholderBalanceOk(str) {
  let depth = 0;
  for (const ch of str) {
    if (ch === "{") depth++;
    else if (ch === "}") {
      depth--;
      if (depth < 0) return false;
    }
  }
  return depth === 0;
}

// ---------------------------------------------------------------------------
// 1. 词典一致性
// ---------------------------------------------------------------------------
const zhUI = readDict(path.join(MSG, "zh-CN", "ui.ts"), "zhUI");
const enUI = readDict(path.join(MSG, "en", "ui.ts"), "enUI");
const enApi = readDict(path.join(MSG, "en", "api.ts"), "enApi");
const enJobs = readDict(path.join(MSG, "en", "jobs.ts"), "enJobs");
const enAudit = readDict(path.join(MSG, "en", "audit.ts"), "enAudit");
const enServerMisc = readDict(path.join(MSG, "en", "serverMisc.ts"), "enServerMisc");
const enLegacy = readDict(path.join(MSG, "en", "legacyText.ts"), "enLegacyText");

checkPlaceholderSyntax(zhUI, "zhUI");
checkPlaceholderSyntax(enUI, "enUI");
checkPlaceholderSyntax(enApi, "enApi");
checkPlaceholderSyntax(enJobs, "enJobs");
checkPlaceholderSyntax(enAudit, "enAudit");
checkPlaceholderSyntax(enServerMisc, "enServerMisc");

for (const [key, { loc: at }] of zhUI) {
  if (!/^ui\.[a-z0-9_]+(\.[a-z0-9_]+)+$/.test(key)) {
    fail(at, `UI 词典 key 不符合 ui.<domain>.<slug> 规范：${key}`);
  }
}
for (const key of enUI.keys()) {
  if (!zhUI.has(key)) fail(enUI.get(key).loc, `enUI 多出 key（zh-CN 词典没有）：${key}`);
}
for (const [key, zh] of zhUI) {
  const en = enUI.get(key);
  if (!en) {
    fail(zh.loc, `enUI 缺少 key：${key}`);
    continue;
  }
  const zhPh = placeholders(zh.value).join(",");
  const enPh = placeholders(en.value).join(",");
  if (zhPh !== enPh) {
    fail(en.loc, `占位符不一致（zh: {${zhPh}} / en: {${enPh}}）：${key}`);
  }
  if (ZH_RE.test(en.value) && !ZH_INTENTIONAL_UI.has(key)) {
    fail(en.loc, `英文 UI 词条残留中文（如属有意保留请加入 ZH_INTENTIONAL_UI 并写明理由）：${key}`);
  }
  if (!en.value.trim()) fail(en.loc, `英文 UI 值为空：${key}`);
}
for (const [key, { loc: at }] of enUI) {
  if (ZH_INTENTIONAL_UI.has(key) && !ZH_RE.test(enUI.get(key).value)) {
    fail(at, `ZH_INTENTIONAL_UI 词条 ${key} 已不含中文，可以移出白名单`);
  }
}

const serverDicts = [
  ["enApi", enApi, /^api\.[a-z0-9_]+$/],
  ["enJobs", enJobs, /^(job|joblog|autoscrape)\.[a-z0-9_]+$/],
  ["enAudit", enAudit, /^(audit|action)\.[a-z0-9_]+$/],
  ["enServerMisc", enServerMisc, /^(issue|detail|organize|scope)\.[a-z0-9_]+$/],
];
const serverKeys = new Map();
for (const [name, dict, re] of serverDicts) {
  for (const [key, { value, loc: at }] of dict) {
    if (!re.test(key)) fail(at, `${name} key 不符合命名词表：${key}`);
    if (serverKeys.has(key)) {
      fail(at, `服务端词典 key 跨文件重复（已出现在 ${serverKeys.get(key)}）：${key}`);
    } else {
      serverKeys.set(key, name);
    }
    if (ZH_RE.test(value)) fail(at, `${name} 英文值残留中文：${key}`);
    if (!value.trim()) fail(at, `${name} 英文值为空：${key}`);
  }
}

for (const [key, { loc: at }] of enLegacy) {
  if (!key) fail(at, "兼容词典存在空 key");
}

// ---------------------------------------------------------------------------
// 2. 后端审计动作码 ↔ audit.<code>
// ---------------------------------------------------------------------------
const AUDIT_GO = path.join(ROOT, "internal", "auditmeta", "actions.go");
const auditDictCodes = new Set();
for (const key of enAudit.keys()) {
  if (key.startsWith("audit.")) auditDictCodes.add(key.slice("audit.".length));
}
if (!fs.existsSync(AUDIT_GO)) {
  problems.push("找不到后端审计动作表：internal/auditmeta/actions.go");
} else {
  const src = fs.readFileSync(AUDIT_GO, "utf8");
  const goCodes = new Set();
  // 位置式 Action{"中文", "code"} 与命名式 Action{Label: "...", Code: "code"} 都提取。
  for (const m of src.matchAll(/\{"[^"]*",\s*"([a-z][a-z0-9_]*)"\}/g)) goCodes.add(m[1]);
  for (const m of src.matchAll(/\bCode:\s*"([a-z][a-z0-9_]*)"/g)) goCodes.add(m[1]);
  for (const code of [...goCodes].sort()) {
    if (!auditDictCodes.has(code)) {
      problems.push(`审计动作码 ${code} 没有英文词条：请在 messages/en/audit.ts 加 "audit.${code}"`);
    }
  }
  for (const code of [...auditDictCodes].sort()) {
    if (!goCodes.has(code)) {
      problems.push(`audit.${code} 在 internal/auditmeta/actions.go 里已没有对应动作码（死词条）`);
    }
  }
}

// ---------------------------------------------------------------------------
// 3. 后端错误码 ↔ api.<code>（Go 调用用轻量词法切实参）
// ---------------------------------------------------------------------------
function goFiles() {
  const out = [];
  for (const base of ["internal", "cmd"]) {
    const dir = path.join(ROOT, base);
    if (!fs.existsSync(dir)) continue;
    const walk = (d) => {
      for (const ent of fs.readdirSync(d, { withFileTypes: true })) {
        const p = path.join(d, ent.name);
        if (ent.isDirectory()) walk(p);
        else if (ent.isFile() && p.endsWith(".go") && !p.endsWith("_test.go")) out.push(p);
      }
    };
    walk(dir);
  }
  return out.sort();
}

/** 从 `(` 后按顶层逗号切参数，跳过字符串、注释与嵌套括号。 */
function splitGoArgs(src, start) {
  const args = [];
  let buf = "";
  let depth = 0;
  let i = start;
  let quote = "";
  while (i < src.length) {
    const ch = src[i];
    if (quote) {
      buf += ch;
      if (quote === "`") {
        if (ch === "`") quote = "";
        i++;
        continue;
      }
      if (ch === "\\") {
        buf += src[i + 1] ?? "";
        i += 2;
        continue;
      }
      if (ch === quote) quote = "";
      i++;
      continue;
    }
    if (ch === "/" && src[i + 1] === "/") {
      const nl = src.indexOf("\n", i);
      if (nl < 0) break;
      i = nl;
      continue;
    }
    if (ch === "/" && src[i + 1] === "*") {
      const end = src.indexOf("*/", i + 2);
      if (end < 0) break;
      i = end + 2;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      quote = ch;
      buf += ch;
      i++;
      continue;
    }
    if ("([{".includes(ch)) {
      depth++;
      buf += ch;
      i++;
      continue;
    }
    if (")]}".includes(ch)) {
      if (depth === 0) {
        args.push(buf);
        return args;
      }
      depth--;
      buf += ch;
      i++;
      continue;
    }
    if (ch === "," && depth === 0) {
      args.push(buf);
      buf = "";
      i++;
      continue;
    }
    buf += ch;
    i++;
  }
  args.push(buf);
  return args;
}

const ERRC_ARG_INDEX = { WriteErrC: 2, WriteErrE: 3 };
const apiCallCodes = new Set();
const goSources = goFiles();

/** 读 errorResponse{...} 字面量里的 Code 字符串（跳过嵌套括号/字符串/注释）。 */
function errorResponseLiteralCodes(src) {
  const out = [];
  let pos = 0;
  while (true) {
    const idx = src.indexOf("errorResponse{", pos);
    if (idx < 0) break;
    const open = idx + "errorResponse".length;
    let depth = 0;
    let i = open;
    let quote = "";
    for (; i < src.length; i++) {
      const ch = src[i];
      if (quote) {
        if (quote === "`") {
          if (ch === "`") quote = "";
        } else if (ch === "\\") {
          i++;
        } else if (ch === quote) {
          quote = "";
        }
        continue;
      }
      if (ch === '"' || ch === "'" || ch === "`") {
        quote = ch;
        continue;
      }
      if (ch === "/" && src[i + 1] === "/") {
        const nl = src.indexOf("\n", i);
        if (nl < 0) break;
        i = nl;
        continue;
      }
      if (ch === "/" && src[i + 1] === "*") {
        const end = src.indexOf("*/", i + 2);
        if (end < 0) break;
        i = end + 1;
        continue;
      }
      if (ch === "{") depth++;
      else if (ch === "}") {
        depth--;
        if (depth === 0) break;
      }
    }
    const m = src.slice(open + 1, i).match(/\bCode:\s*"([a-z][a-z0-9_]*)"/);
    if (m) out.push(m[1]);
    pos = i + 1;
  }
  return out;
}

// 只对「静态可判定」的 params 做实参与模板占位符对齐：
// nil / 空字面量 = 什么都不提供；复合字面量按 key 集合判定；已知 detail 辅助函数
// 视为提供 detail 系列字段（前端 trApiParams 会从 detail_code 派生 detail/detail_text）；
// 其余标识符或复杂表达式无法静态判定，留给调用方与类型系统，门禁不猜测。
const DETAIL_FAMILY = new Set(["detail", "detail_text", "detail_reason", "detail_reason_text", "detail_code"]);
const DETAIL_HELPER_KEYS = new Set(DETAIL_FAMILY);
function staticParamKeys(expr) {
  const trimmed = expr.trim();
  if (!trimmed || trimmed === "nil") return new Set();
  if (/^(?:model\.)?NoteParams\s*\{/.test(trimmed) || /^map\[string\](?:any|interface\{\})\s*\{/.test(trimmed)) {
    const brace = trimmed.indexOf("{");
    const keys = new Set();
    for (const m of trimmed.slice(brace).matchAll(/"([a-z][a-z0-9_]*)"\s*:/g)) keys.add(m[1]);
    return keys;
  }
  if (/^viewerDetailParams\s*\(/.test(trimmed)) {
    const keys = new Set(DETAIL_HELPER_KEYS);
    // viewerDetailParams(inner) 会保留 inner 里的键，再把 detail 系列交给前端派生。
    for (const m of trimmed.matchAll(/"([a-z][a-z0-9_]*)"\s*:/g)) keys.add(m[1]);
    return keys;
  }
  if (/^(?:causeDetail|cueParseDetail|tagDetail|core\.DetailParams|core\.DetailTextParams)\s*\(/.test(trimmed)) {
    return new Set(DETAIL_HELPER_KEYS);
  }
  return null;
}

function goLine(src, index) {
  return src.slice(0, index).split("\n").length;
}

for (const file of goSources) {
  const src = fs.readFileSync(file, "utf8");
  const re = /\b(WriteErrC|WriteErrE)\s*\(/g;
  let m;
  while ((m = re.exec(src))) {
    const before = src.slice(Math.max(0, m.index - 12), m.index);
    if (/\bfunc\s+$/.test(before)) continue; // 函数定义，不是调用
    const idx = ERRC_ARG_INDEX[m[1]];
    const args = splitGoArgs(src, re.lastIndex);
    if (args.length <= idx) continue;
    const lit = args[idx].trim().match(/^"([a-z][a-z0-9_]*)"/);
    if (!lit) continue;
    const code = lit[1];
    apiCallCodes.add(code);
    const tpl = enApi.get("api." + code);
    if (!tpl) continue;
    const need = placeholders(tpl.value);
    if (m[1] === "WriteErrC") {
      if (need.length === 0) continue;
      const paramsExpr = args.length > 4 ? args[4] : "";
      const keys = staticParamKeys(paramsExpr);
      if (keys == null) continue;
      const missing = need.filter((k) => !keys.has(k));
      if (missing.length > 0) {
        problems.push(
          `${rel(file)}:${goLine(src, m.index)} WriteErrC("${code}") 的英文模板需要占位符 {${missing.join("}, {")}}，但静态 params 未提供`,
        );
      }
    } else {
      const outside = need.filter((k) => !DETAIL_FAMILY.has(k));
      if (outside.length > 0) {
        problems.push(
          `${rel(file)}:${goLine(src, m.index)} WriteErrE fallback 错误码 "${code}" 的英文模板只允许 detail 系列占位符，发现 {${outside.join("}, {")}}`,
        );
      }
    }
  }
  for (const nm of src.matchAll(/\bNewAppError\s*\(\s*"([a-z][a-z0-9_]*)"/g)) apiCallCodes.add(nm[1]);
  for (const code of errorResponseLiteralCodes(src)) apiCallCodes.add(code);
}

const apiDictCodes = new Set();
for (const key of enApi.keys()) {
  if (key.startsWith("api.")) apiDictCodes.add(key.slice("api.".length));
}
const referenced = new Set();
for (const file of goSources) {
  const src = fs.readFileSync(file, "utf8");
  for (const m of src.matchAll(/"([a-z][a-z0-9_]*)"/g)) referenced.add(m[1]);
}
for (const file of listWebFiles()) {
  if (rel(file).includes("/i18n/")) continue;
  const src = fs.readFileSync(file, "utf8");
  for (const m of src.matchAll(/"([a-z][a-z0-9_]*)"/g)) referenced.add(m[1]);
  for (const m of src.matchAll(/'([a-z][a-z0-9_]*)'/g)) referenced.add(m[1]);
}

for (const code of [...apiCallCodes].sort()) {
  if (!apiDictCodes.has(code)) {
    problems.push(`后端错误码 ${code} 没有英文词条：请在 messages/en/api.ts 加 "api.${code}"`);
  }
}
for (const code of [...apiDictCodes].sort()) {
  if (!apiCallCodes.has(code) && !referenced.has(code)) {
    problems.push(`api.${code} 在 Go 与前端源码里都没有引用（死词条）`);
  }
}

// ---------------------------------------------------------------------------
// 4. 源码 AST：t() 静态 key + 兼容边界中文兜底
// ---------------------------------------------------------------------------
function listWebFiles() {
  const out = [];
  const walk = (d) => {
    for (const ent of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, ent.name);
      if (ent.isDirectory()) {
        if (ent.name === "node_modules" || ent.name === "coverage") continue;
        walk(p);
      } else if (ent.isFile() && /\.(ts|tsx)$/.test(ent.name) && !ent.name.endsWith(".d.ts")) {
        out.push(p);
      }
    }
  };
  if (fs.existsSync(WEB)) walk(WEB);
  return out.sort();
}

/** 旧门禁的归一化口径：${x} 与 {x} 都视为同一占位符，空白忽略。 */
function normLegacy(str) {
  return str
    .replace(/\$\{[^}]*\}/g, "\u0001")
    .replace(/\{[A-Za-z_][\w]*\}/g, "\u0001")
    .replace(/\s+/g, "");
}

const legacyExact = new Set(enLegacy.keys());
const legacyNorm = new Set([...enLegacy.keys()].map(normLegacy));
function legacyCovers(rawOrPattern) {
  return legacyExact.has(rawOrPattern) || legacyNorm.has(normLegacy(rawOrPattern));
}

/** 把模板字面量转成与词典 key 可比的模式串（每个 ${x} 归一为占位符）。 */
function templatePattern(node) {
  let out = node.head.text;
  for (const span of node.templateSpans) {
    out += "${x}" + span.literal.text;
  }
  return out;
}

/** 收集调用首参里的中文字面量/模板模式，返回 [{ text, node, template }]。 */
function chineseSegments(arg) {
  const out = [];
  const visit = (node) => {
    const n = unwrap(node);
    if (!n) return;
    if (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) {
      if (ZH_RE.test(n.text)) out.push({ text: n.text, node: n, template: false });
      return;
    }
    if (ts.isTemplateExpression(n)) {
      const pattern = templatePattern(n);
      if (ZH_RE.test(pattern)) out.push({ text: pattern, node: n, template: true });
      return;
    }
    ts.forEachChild(n, visit);
  };
  visit(arg);
  return out;
}

function calleeName(call) {
  const expr = call.expression;
  if (ts.isIdentifier(expr)) return expr.text;
  if (ts.isPropertyAccessExpression(expr)) return expr.name.text;
  return null;
}

function hasChineseLiteralInArgs(call) {
  let found = false;
  for (const arg of call.arguments) {
    const visit = (n) => {
      const x = unwrap(n);
      if (!x) return;
      if (ts.isStringLiteral(x) || ts.isNoSubstitutionTemplateLiteral(x) || ts.isTemplateExpression(x)) {
        const text = ts.isTemplateExpression(x) ? templatePattern(x) : x.text;
        if (ZH_RE.test(text)) found = true;
        return;
      }
      ts.forEachChild(x, visit);
    };
    visit(arg);
  }
  return found;
}

const legacyCallNames = new Set([
  "trText",
  "toastOk",
  "toastErr",
  "toastWarn",
  "toastInfo",
  "setPreview",
  "setDone",
  "confirm",
]);

const uiRefs = new Set();
for (const file of listWebFiles()) {
  counts.files++;
  const relPath = rel(file);
  if (relPath.startsWith("webapp/src/i18n/")) continue;
  const isTest = /\.test\.(ts|tsx)$/.test(file);
  const sf = parseFile(file);

  const visit = (node) => {
    if ((ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) && node.text.startsWith("ui.")) {
      uiRefs.add(node.text);
    }
    if (ts.isCallExpression(node)) {
      const name = calleeName(node);
      // --- t(key, vars) ---
      if (name === "t" && ts.isIdentifier(node.expression)) {
        const arg0 = node.arguments[0];
        if (!arg0) {
          fail(loc(sf, node), "t() 缺少 key 实参");
        } else {
          const unwrapped = unwrap(arg0);
          const literal = stringValue(unwrapped);
          if (literal != null) {
            counts.uiCalls++;
            const entry = zhUI.get(literal);
            if (!entry) {
              fail(loc(sf, node), `t() 使用了词典里不存在的 key：${literal}`);
            } else {
              const need = LITERAL_PLACEHOLDER_UI.has(literal) ? [] : placeholders(entry.value);
              if (need.length > 0) {
                const varsArg = node.arguments[1];
                if (!varsArg) {
                  fail(loc(sf, node), `t("${literal}") 需要 vars 实参：{${need.join(", ")}}`);
                } else {
                  const varsNode = unwrap(varsArg);
                  if (varsNode && ts.isObjectLiteralExpression(varsNode)) {
                    const provided = new Set();
                    let hasSpread = false;
                    for (const prop of varsNode.properties) {
                      if (ts.isSpreadAssignment(prop)) {
                        hasSpread = true;
                        continue;
                      }
                      if (ts.isShorthandPropertyAssignment(prop)) provided.add(prop.name.text);
                      else if (ts.isPropertyAssignment(prop)) {
                        const n = propertyName(prop.name);
                        if (n != null) provided.add(n);
                      }
                    }
                    if (!hasSpread) {
                      for (const p of need) {
                        if (!provided.has(p)) {
                          fail(loc(sf, varsArg), `t("${literal}") 缺少占位符变量 ${p}`);
                        }
                      }
                    }
                  }
                }
              }
            }
          } else if (ts.isTemplateExpression(unwrapped)) {
            fail(loc(sf, node), "t() 首参不能是模板字符串，必须是静态 ui.* key");
          } else if (ts.isBinaryExpression(unwrapped) && unwrapped.operatorToken.kind === ts.SyntaxKind.PlusToken) {
            fail(loc(sf, node), "t() 首参不能拼接动态字符串，必须是静态 ui.* key");
          } else if (ts.isNewExpression(unwrapped)) {
            fail(loc(sf, node), "t() 首参不能是表达式构造结果");
          }
        }
      }

      // --- 兼容边界调用 ---
      if (name === "__t" && ts.isIdentifier(node.expression)) {
        fail(loc(sf, node), "旧翻译别名 __t 已移除：UI 文案统一用 t(key, vars)，兼容文本用 trText(text)");
      }
      if (name && legacyCallNames.has(name)) {
        const exprText = node.expression.getText(sf);
        if (name === "trText" && ts.isIdentifier(node.expression)) {
          const first = node.arguments[0] && stringValue(node.arguments[0]);
          if (first != null && first.startsWith("ui.")) {
            fail(loc(sf, node), `trText() 不能接收语义 key（会原样显示）：请改用 t("${first}")`);
          }
          if (first != null && /^(api|job|joblog|autoscrape|audit|action|issue|detail|organize|scope)\./.test(first)) {
            fail(loc(sf, node), `trText() 不能接收服务端词典 key：${first}`);
          }
        }
        if ((name === "confirm" && exprText === "confirm") || exprText === "window.confirm") {
          // window.confirm / confirm 都纳入首参中文检查
        }
        const arg0 = node.arguments[0];
        if (arg0) {
          const segs = chineseSegments(arg0);
          if (segs.length > 0) counts.compatCalls++;
          if (!isTest) {
            for (const seg of segs) {
              if (!legacyCovers(seg.text)) {
                fail(
                  loc(sf, seg.node),
                  `兼容边界中文没有 enLegacyText 兜底：${seg.text.slice(0, 60)}（新文案请改用 t(语义 key)）`,
                );
              }
            }
          }
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
}

// UI 词典每个 key 必须在非 i18n 的源码/测试里被字符串字面量引用，防止残留死词条。
// 只统计完整字面量（t("ui.x")、条件里的 "ui.x" 等）；动态拼接 key 无法静态判定，不计入。
for (const [key, { loc: at }] of zhUI) {
  if (!uiRefs.has(key)) {
    fail(at, `UI 词条在 webapp/src 非 i18n 源码（含测试）里没有被引用（死词条）：${key}`);
  }
}

// ---------------------------------------------------------------------------
// 输出
// ---------------------------------------------------------------------------
if (problems.length > 0) {
  console.error(`i18n 门禁失败（${problems.length} 项）：`);
  const limit = 120;
  for (const p of problems.slice(0, limit)) console.error("  " + p);
  if (problems.length > limit) console.error(`  ……另有 ${problems.length - limit} 项`);
  process.exit(1);
}

console.log(
  [
    "i18n 门禁通过：",
    `UI 词条 ${zhUI.size}（中英 key/占位符一致）`,
    `服务端词条 ${serverKeys.size}（api ${enApi.size} / jobs ${enJobs.size} / audit ${enAudit.size} / misc ${enServerMisc.size}）`,
    `兼容词典 ${enLegacy.size} 条`,
    `审计动作 ${auditDictCodes.size} 个、错误码 ${apiDictCodes.size} 个均双向对齐`,
    `扫描 ${counts.files} 个源文件：t() ${counts.uiCalls} 处、兼容边界中文 ${counts.compatCalls} 处均有兜底`,
  ].join("\n  "),
);