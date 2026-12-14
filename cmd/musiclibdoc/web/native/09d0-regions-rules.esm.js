/* 原生 ES module 构建产物（源：web-src/09d0-regions-rules.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";

/* 分类规则的文本格式：每行「目录 | 关键词,关键词 | 字形」，后两段可省。
 * 字形只认 han / kana / hangul / latin；这里只做纯字符串解析与序列化，不读 DOM。
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @export regions: categoryLines, orgScripts, parseCategoryLines
 */
export const orgScripts = ["han", "kana", "hangul", "latin"];

export function parseCategoryLines(text) {
  const out = [];
  String(text || "").split("\n").forEach((line) => {
    const t = line.trim();
    if (!t || t.startsWith("#")) return;
    const parts = t.split("|").map((x) => x.trim());
    const dir = parts[0] || "";
    if (!dir) return;
    const rule = { dir: dir };
    const kws = (parts[1] || "").split(/[,，、]/).map((x) => x.trim()).filter(Boolean);
    if (kws.length) rule.keywords = kws;
    const script = (parts[2] || "").toLowerCase();
    if (orgScripts.includes(script)) rule.script = script;
    out.push(rule);
  });
  return out;
}

export function categoryLines(cats) {
  return (cats || []).map((c) => {
    const dir = c.dir || "";
    const kw = (c.keywords || []).join(",");
    const sc = c.script || "";
    if (!kw && !sc) return dir;
    return dir + " | " + kw + " | " + sc;
  }).join("\n");
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, { categoryLines, orgScripts, parseCategoryLines });
