import fs from "node:fs";
import path from "node:path";
import { expect, openHome, test } from "./fixtures.mjs";

const SRC = path.resolve("cmd/musiclibdoc/web-src");

/** 读 `*.esm.js` 头部声明：@export 命名空间 + 成员（一个分段可以声明多个命名空间）。 */
function esmSegments() {
  const out = [];
  const re = new RegExp(`@export\\s+([\\w.]+)\\s*:\\s*([^\\n*]+)`, "g");
  for (const name of fs.readdirSync(SRC).filter((n) => n.endsWith(".esm.js")).sort()) {
    const text = fs.readFileSync(path.join(SRC, name), "utf8");
    for (const m of text.matchAll(re)) {
      out.push({
        file: name,
        ns: m[1].trim(),
        // 头部成员可能是 `main=bindMainEvents`（公共名=本地名），运行时挂的是公共名
        members: m[2].split(",").map((s) => s.trim().split("=")[0]).filter(Boolean),
      });
    }
  }
  return out;
}

const segments = esmSegments();

test("ES module 分段：头部声明与运行时挂载一一对应", async ({ page }) => {
  expect(segments.length).toBeGreaterThan(0);
  await openHome(page);
  const report = await page.evaluate((list) => {
    const missing = [];
    for (const seg of list) {
      let box = window.MLD;
      for (const part of seg.ns.split(".")) box = box && box[part];
      for (const mem of seg.members) {
        if (!box || box[mem] === undefined) missing.push(`${seg.file}: ${seg.ns}.${mem}`);
      }
    }
    return missing;
  }, segments);
  expect(report, "ESM 段声明的成员必须真的挂到命名空间上").toEqual([]);
});

test("ES module 分段：不向全局泄漏新变量", async ({ page }) => {
  await openHome(page);
  const leaked = await page.evaluate((names) => {
    // 只看 window 的自有属性：页面上 id="cookieRows" 这类命名元素也会通过
    // `n in window` 命中（浏览器命名属性），但那不是脚本泄漏。
    const own = (n) => Object.prototype.hasOwnProperty.call(window, n);
    return names.filter((n) => own(n) && !["MLD"].includes(n));
  }, segments.flatMap((s) => s.members));
  expect(leaked).toEqual([]);
});

test("分类规则纯函数：解析与序列化可往返", async ({ page }) => {
  await openHome(page);
  const out = await page.evaluate(() => {
    const { parseCategoryLines, categoryLines, orgScripts } = window.MLD.regions;
    const text = "华语 | 周杰伦,邓丽君 | han\n纯音乐\n# 注释行忽略\n  \n日系 | | kana";
    const parsed = parseCategoryLines(text);
    return { parsed, roundtrip: categoryLines(parsed), scripts: orgScripts };
  });
  expect(out.parsed).toEqual([
    { dir: "华语", keywords: ["周杰伦", "邓丽君"], script: "han" },
    { dir: "纯音乐" },
    { dir: "日系", script: "kana" },
  ]);
  expect(out.roundtrip).toBe("华语 | 周杰伦,邓丽君 | han\n纯音乐\n日系 |  | kana");
  expect(out.scripts).toEqual(["han", "kana", "hangul", "latin"]);
});

test("批量标记跳过清单：超过 100 条时表格只列 100 行，副标题写明其余条数", async ({ page }) => {
  await openHome(page);
  // 这条覆盖的是 showFlagSkipped 的截断分支：以前只测过「跳过几首」的小清单，
  // 100 条之后被静默截断、用户以为只有这些是没人测试的空白区。
  const rows = Array.from({ length: 105 }, (_, i) => ({
    name: `曲目${i + 1}`,
    reason_code: "api/flag_write_failed",
    reason: "写入失败",
  }));
  await page.evaluate((list) => window.MLD.main.showFlagSkipped("标记已处理", list), rows);

  await expect(page.locator("#modalTitle")).toHaveText("跳过");
  await expect(page.locator("#modalSub")).toContainText("105 首");
  await expect(page.locator("#modalSub")).toContainText("其余 5 条未显示");
  // 表格 = 表头 1 行 + 前 100 条，多出来的一条也不能混进来
  await expect(page.locator("#modalBody table tbody tr")).toHaveCount(100);
  await expect(page.locator("#modalBody table tbody tr td:first-child").first()).toHaveText("曲目1");
  await expect(page.locator("#modalBody table tbody tr td:first-child").last()).toHaveText("曲目100");

  // 恰好 100 条时不能出现「其余 0 条」这种无意义提示
  await page.evaluate(() => {
    window.MLD.ui.hideModal();
    window.MLD.main.showFlagSkipped(
      "标记已处理",
      Array.from({ length: 100 }, (_, i) => ({ name: `曲${i + 1}` })),
    );
  });
  await expect(page.locator("#modalBody table tbody tr")).toHaveCount(100);
  await expect(page.locator("#modalSub")).not.toContainText("其余");
});

test("专辑候选模板：本地多出/平台多出与推荐位仍按契约渲染", async ({ page }) => {
  await openHome(page);
  const out = await page.evaluate(() => {
    const d = {
      local_count: 3,
      current: { name: "旧名字" },
      versions: [
        { name: "新名字", source: "netease", artist: "某歌手", year: 2004, score: 92,
          tracks_total: 12, title_hits: 11, has_detail: true,
          songs_only_local: ["本地多出曲"], songs_only_remote: ["平台多出曲"],
          songs_sample: ["A", "B"] },
        { name: "旧名字", source: "qq", artist: "某歌手", tracks_total: 12, has_detail: false },
      ],
      artist_albums: [{ id: 5, source: "netease", name: "别的专辑", artist: "某歌手" }],
    };
    const r = window.MLD.actions.versionListHtml(d, { matchOnly: true }, null);
    return { html: r.html, count: r.versions.length, others: r.others.length };
  });
  expect(out.count).toBe(2);
  expect(out.others).toBe(1);
  expect(out.html).toContain('data-pick="0"');
  expect(out.html).toContain('data-pick="1"');
  expect(out.html).toContain('data-manual="0"');
  expect(out.html).toContain("本地多出曲");
  expect(out.html).toContain("平台多出曲");
  expect(out.html).toContain("rec-tag"); // 第一个候选是推荐位
  expect(out.html).toContain("当前"); // 名字与 current 一致的第二个候选
});
