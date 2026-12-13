/* 分类规则的文本格式：每行「目录 | 关键词,关键词 | 字形」，后两段可省。
 * 字形只认 han / kana / hangul / latin；这里只做纯字符串解析与序列化，不读 DOM。
 * @export regions: categoryLines, orgScripts, parseCategoryLines
 */
(function (MLD) {
const orgScripts = ["han", "kana", "hangul", "latin"];

function parseCategoryLines(text) {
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

function categoryLines(cats) {
  return (cats || []).map((c) => {
    const dir = c.dir || "";
    const kw = (c.keywords || []).join(",");
    const sc = c.script || "";
    if (!kw && !sc) return dir;
    return dir + " | " + kw + " | " + sc;
  }).join("\n");
}

MLD.regions = MLD.regions || {};
Object.assign(MLD.regions, { orgScripts, parseCategoryLines, categoryLines });
})(window.MLD = window.MLD || {});
