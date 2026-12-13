import { expect, expectNoHorizontalOverflow, openHome, test } from "./fixtures.mjs";

test.describe("登录页语言", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("切换英文后刷新仍保持英文", async ({ page }) => {
    await page.goto("/login.html");
    await expect(page.locator("#go")).toBeEnabled();
    const reloaded = page.waitForEvent("domcontentloaded");
    await page.locator("#langSel").selectOption("en");
    await reloaded;

    await expect(page.locator("#langSel")).toHaveValue("en");
    await expect(page.locator("#modeTitle")).toHaveText("Sign in");
    await expect(page.locator("#go")).toHaveText("Enter");
    expect(await page.evaluate(() => localStorage.getItem("ld_lang"))).toBe("en");
  });
});

test("设置内切英文后保持生效，390px 下关键控件不溢出", async ({ page }) => {
  await openHome(page);
  await page.locator("#btnSettings").click();
  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator("#cfgLang")).toBeVisible();
  const reloaded = page.waitForEvent("domcontentloaded");
  await page.locator("#cfgLang").selectOption("en");
  await reloaded;

  await expect(page.locator("#btnSettings")).toHaveText("Settings");
  expect(await page.evaluate(() => localStorage.getItem("ld_lang"))).toBe("en");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator("#cfgLang")).toHaveValue("en");
  await expect(page.locator('[data-dtab="appearance"]')).toHaveText("Appearance settings");
  await expectNoHorizontalOverflow(page);
  await expect(page.locator("#cfgSave")).toHaveText("Save settings");
  await expect(page.locator("#cfgSave")).toBeInViewport();
});

test("新后端错误按详情码翻译，旧任务仍兼容中文正则", async ({ page }) => {
  await openHome(page);
  const text = await page.evaluate(() => {
    window.setLang("en");
    return {
      api: window.trApi({
        code: "mark_save_failed",
        error: "标记保存失败：磁盘已满",
        params: { detail: "磁盘已满", detail_code: "internal_error" },
      }),
      message: window.trJobMessage({
        message_code: "scan_roots_unreadable",
        message: "音乐目录不可读取",
        message_params: { detail: "磁盘已满", detail_code: "internal_error" },
      }),
      log: window.trJobLog({
        l: "error",
        log_code: "lyrics_save_failed",
        m: "下载结果：1 首曲库保存失败：磁盘已满",
        log_params: { n: 1, detail: "磁盘已满", detail_code: "internal_error" },
      }),
      result: window.trJobResult({
        reason: "磁盘已满",
        reason_params: { detail: "磁盘已满", detail_code: "internal_error" },
      }),
      explicit: window.trApi({
        code: "lyrics_write_failed",
        error: "permission denied",
        params: { detail: "permission denied", detail_code: "lrc_write_io" },
      }),
      info: window.trJobLog({
        l: "info",
        log_code: "verify_item",
        m: "Song：纯音乐",
        log_params: { name: "Song", detail: "纯音乐" },
      }),
      legacy: window.trJobResult({ reason: "音频重命名 → Song.flac（歌词同步改名）" }),
    };
  });

  const internal = "The operation failed because of an internal error. Check the server or task log for details.";
  expect(text.api).toBe(`Failed to save the mark: ${internal}`);
  expect(text.message).toBe(`Music directories are not readable; scan aborted: ${internal}`);
  expect(text.log).toBe(`Save result: failed to save 1 tracks to the library: ${internal}`);
  expect(text.result).toBe(internal);
  expect(text.explicit).toBe("File write failed: permission denied");
  expect(text.info).toBe("Song: Instrumental");
  expect(text.legacy).toBe("Audio renamed → Song.flac (lyrics renamed too)");
});
