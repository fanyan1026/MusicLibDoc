import { expect, openHome, test } from "./fixtures.mjs";

test("扫描任务进度可打开和关闭详情，且不执行真实扫描", async ({ page }) => {
  const job = {
    id: "e2e-scan-1",
    kind: "scan",
    title: "扫描音乐库",
    status: "running",
    stage: "扫描文件",
    progress: 3,
    total: 8,
    elapsed: 1.25,
    message: "正在处理 Artist / Album",
    logs: [{ l: "info", t: "12:00:00", m: "扫描中" }],
    summary: {},
  };
  let scanStarted = false;
  let scanRequests = 0;
  await page.route(url => url.pathname === "/api/jobs", route => route.fulfill({
    json: {
      running: scanStarted ? [job] : [],
      queued: [],
      scan_busy: scanStarted,
    },
  }));
  await page.route(url => url.pathname === "/api/scan", route => {
    scanStarted = true;
    scanRequests++;
    return route.fulfill({ json: job });
  });

  await openHome(page);
  await page.locator("#btnScan").click();
  await expect(page.locator("#jobbar")).toBeVisible();
  await expect(page.locator("#jobTitle")).toHaveText("扫描音乐库");
  await expect(page.locator("#jobCount")).toContainText("3/8");
  expect(scanRequests).toBe(1);

  await page.locator("#jobDetail").click();
  await expect(page.locator("#jobModal")).toBeVisible();
  await expect(page.locator("#jobModalTitle")).toHaveText("任务详情");
  await expect(page.locator("#jobModalSub")).toHaveText("e2e-scan-1 · scan");
  await expect(page.locator("#jobModalBody")).toContainText("进行中");
  await expect(page.locator("#jobModalBody")).toContainText("3/8");
  await expect(page.locator("#jobRetryFailed")).toHaveCount(0);

  await page.keyboard.press("Escape");
  await expect(page.locator("#jobModal")).toBeHidden();
  expect(scanRequests).toBe(1);
});
