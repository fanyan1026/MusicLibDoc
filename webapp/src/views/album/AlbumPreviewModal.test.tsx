// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { AlbumPreviewModal } from "./AlbumPreviewModal";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const doneJob = {
  id: "pv1",
  status: "done",
  progress: 6,
  total: 6,
  summary: {
    matched: true,
    platform: { name: "QQ音乐", source: "qq" },
    counts: { missing: 1, cover: 1, skip: 1, locked: 1, no_candidate: 1 },
    items: [
      {
        id: "t1",
        name: "缺词曲",
        action: "download",
        status: "missing",
        local: { lines: 0, coverage: 0 },
        candidate: { source: "qq", score: 93.4, lines: 2, coverage: 1, text: "[00:01.00]平台歌词\n[00:02.5]第二句" },
        diff: { sim: 0.5, line_delta: 1, coverage_before: 0, coverage_after: 1 },
      },
      {
        id: "t2",
        name: "已有词曲",
        action: "cover",
        status: "ok",
        local: { lines: 2, coverage: 0.5, text: "[00:01.00]本地歌词" },
        candidate: { source: "qq", score: 80, lines: 3, coverage: 1, text: "[00:01.00]候选歌词" },
        diff: { sim: 0.8, line_delta: 0, coverage_before: 0.5, coverage_after: 1, upgrade: true },
      },
      {
        id: "t3",
        name: "差异小曲",
        action: "skip",
        status: "ok",
        local: { lines: 5, coverage: 1, text: "纯文本歌词一\n纯文本歌词二" },
        reason: "本地更优",
      },
      {
        id: "t4",
        name: "锁定曲",
        action: "locked",
        status: "locked",
        local: { lines: 3, coverage: 1, text: "锁定歌词" },
        reason: "已锁定",
      },
      {
        id: "t5",
        name: "无候选曲",
        action: "no_candidate",
        status: "ok",
        local: { lines: 1, coverage: 1, text: "本地" },
        reason: "平台没找到",
      },
      { id: "t6", name: "纯音乐", action: "instrumental", status: "instrumental" },
    ],
  },
};

beforeEach(() => {
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
});

describe("AlbumPreviewModal 整张歌词对比", () => {
  it("打开即发起预览并展示对比明细、自动勾选缺歌词曲目，提交下载时区分覆盖曲目", async () => {
    const posts: Array<{ url: string; body: unknown }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { id: "pv1", status: "queued" });
      }
      if (url === "/api/job?id=pv1") return jsonResponse(200, doneJob);
      if (url === "/api/download" && init?.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();

    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={onClose} />);
    expect((await screen.findAllByText("缺词曲")).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(t("ui.common.lyrics_compare"))).toBeTruthy();
    expect(screen.getByText("晨曲专辑 · qq · QQ音乐")).toBeTruthy();
    expect(await screen.findByText("共 6 首 · 对比 5 首 · 可写 3 首 · 已选 1 首")).toBeTruthy();
    expect(screen.getByText(/缺歌词 1 · 差异大待确认 1 · 差异小跳过 1 · 锁定 1 · 无候选 1/)).toBeTruthy();
    expect(screen.getAllByText("已有词曲").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("补时间轴").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("差异小").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("锁定").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("无候选").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("平台歌词")).toBeTruthy();
    expect(screen.getByText("候选歌词")).toBeTruthy();
    expect(screen.getByText("纯文本歌词一")).toBeTruthy();
    expect(screen.getByText("平台没找到")).toBeTruthy();
    expect(screen.getAllByText("纯音乐").length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole("button", { name: "执行下载 · 1 首" }));
    await waitFor(() => expect(posts.some((x) => x.url === "/api/download")).toBe(true));
    const firstDownload = posts.find((x) => x.url === "/api/download");
    expect(firstDownload?.body).toEqual({ ids: ["t1"], mode: "selected", overwrite_ids: [] });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已提交歌词下载：1 首，进度见任务条")).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(1);

    // 再打开一次，手动勾选已有歌词曲目，验证 overwrite_ids 与全选切换。
    cleanup();
    useUi.setState({ toasts: [] });
    const posts2: Array<{ url: string; body: unknown }> = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") return jsonResponse(200, { id: "pv1" });
      if (url === "/api/job?id=pv1") return jsonResponse(200, doneJob);
      if (url === "/api/download" && init?.method === "POST") {
        posts2.push({ url, body: JSON.parse(String(init.body)) });
        return jsonResponse(200, { ok: true });
      }
      return jsonResponse(200, {});
    }));
    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={onClose} title="下载歌词" />);
    expect((await screen.findAllByText("缺词曲")).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(t("ui.common.download_lyrics"))).toBeTruthy();
    const checks = screen.getAllByRole("checkbox") as HTMLInputElement[];
    expect(checks.length).toBeGreaterThanOrEqual(6);
    // 勾选第 2 个侧栏曲目（已有歌词的 cover 项），它需要进入 overwrite_ids。
    fireEvent.click(checks[1]);
    expect(screen.getByText("执行下载 · 2 首")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.select_all_writable") }));
    expect(screen.getByText("执行下载 · 3 首")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    expect((screen.getByRole("button", { name: t("ui.common.download") }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.select_all_writable") }));
    fireEvent.click(screen.getByRole("button", { name: "执行下载 · 3 首" }));
    await waitFor(() => expect(posts2.length).toBe(1));
    expect(posts2[0].body).toEqual({
      ids: ["t1", "t2", "t3"],
      mode: "selected",
      overwrite_ids: ["t2", "t3"],
    });
  });

  it("预览创建失败展示错误并可重新检索；运行中展示进度", async () => {
    let previewCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") {
        previewCalls += 1;
        if (previewCalls === 1) return jsonResponse(500, { error: "预览任务创建失败", code: "server" });
        return jsonResponse(200, { id: "pv2" });
      }
      if (url === "/api/job?id=pv2") {
        return jsonResponse(200, { id: "pv2", status: "running", progress: 42, total: 100 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={() => undefined} />);
    expect(await screen.findByText("检索失败：预览任务创建失败")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.search_again") }));
    expect(await screen.findByText(/正在逐首检索平台歌词… 42%/)).toBeTruthy();
    expect(previewCalls).toBe(2);
  });

  it("专辑未匹配平台时展示引导，不显示对比列表与可下载按钮", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") return jsonResponse(200, { id: "pv3" });
      if (url === "/api/job?id=pv3") {
        return jsonResponse(200, { id: "pv3", status: "done", summary: { matched: false, message: "尚未匹配平台专辑" } });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={() => undefined} />);
    expect(await screen.findByText("尚未匹配平台专辑")).toBeTruthy();
    expect(screen.getByText(t("ui.common.click_match_album_to_link"))).toBeTruthy();
    expect((screen.getByRole("button", { name: t("ui.common.select_all_writable") }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: t("ui.common.download") }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByText("平台候选")).toBeNull();
  });

  it("全部为纯音乐时展示无可对比条目的空状态", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") return jsonResponse(200, { id: "pv4" });
      if (url === "/api/job?id=pv4") {
        return jsonResponse(200, {
          id: "pv4",
          status: "done",
          summary: { matched: true, counts: {}, items: [{ id: "t6", name: "纯音乐", action: "instrumental" }] },
        });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={() => undefined} />);
    expect(await screen.findByText(t("ui.common.no_comparable_lyrics_entries_for"))).toBeTruthy();
    expect(screen.getByText("共 1 首 · 对比 0 首 · 可写 0 首 · 已选 0 首")).toBeTruthy();
  });

  it("提交下载失败显示错误提示且不关闭弹窗", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/album/download/preview" && init?.method === "POST") return jsonResponse(200, { id: "pv5" });
      if (url === "/api/job?id=pv5") return jsonResponse(200, doneJob);
      if (url === "/api/download" && init?.method === "POST") return jsonResponse(500, { error: "下载队列已满", code: "server" });
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();

    render(<AlbumPreviewModal album={{ id: "a1", name: "晨曲专辑" }} onClose={onClose} />);
    expect((await screen.findAllByText("缺词曲")).length).toBeGreaterThanOrEqual(1);
    fireEvent.click(screen.getByRole("button", { name: "执行下载 · 1 首" }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("下载队列已满"))).toBe(true));
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getAllByText("缺词曲").length).toBeGreaterThanOrEqual(1);
  });
});