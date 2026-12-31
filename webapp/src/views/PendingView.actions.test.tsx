// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { OrganizeRow } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import PendingView from "./PendingView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const rowA = {
  src: "/inbox/a.flac",
  dst: "/music/pop/a.flac",
  title: "晨曲",
  artist: "歌手甲",
  album: "专辑甲",
  album_artist: "群星",
  year: "2020",
  track: "1",
  disc: "1",
} as unknown as OrganizeRow;

const rowB = {
  src: "/inbox/sub/b.flac",
  dst: "/music/rock/b.flac",
  title: "",
  artist: "",
  album: "",
  conflict: "同名文件",
  warn: true,
  lyric: true,
  cover: true,
} as unknown as OrganizeRow;

const rowC = {
  src: "/inbox/c.flac",
  dst: "",
  title: "坏文件",
  blocked: true,
  read_error_code: "read_failed",
} as unknown as OrganizeRow;

const rowD = {
  src: "/inbox/d.flac",
  dst: "",
  title: "错格式",
  blocked: true,
  read_error_code: "format_mismatch",
} as unknown as OrganizeRow;

function pending(items: OrganizeRow[] = [rowA, rowB, rowC, rowD]) {
  return {
    items,
    summary: {
      total: items.length,
      inbox_total: items.length,
      ready: 2,
      conflicts: 1,
      uncertain: 1,
      truncated: false,
    },
    warnings: ["扫描提示一", "扫描提示二"],
  };
}

function setPending(items: OrganizeRow[] = [rowA, rowB, rowC, rowD], folder = "") {
  useTools.setState({
    pending: pending(items),
    pendingError: "",
    pendingLoading: false,
    folder,
  });
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  setPending();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useTools.setState({ pending: null, pendingError: "", pendingLoading: false, folder: "" });
});

describe("PendingView 待整理项交互", () => {
  it("按目录前缀过滤并可显示全部；加载中、空结果与错误状态文案正确", () => {
    setPending([rowA, rowB], "/inbox/sub");
    const { rerender } = render(<PendingView />);
    expect(screen.getByRole("heading", { name: t("ui.common.pending_files") })).toBeTruthy();
    expect(screen.getByText("/inbox/sub")).toBeTruthy();
    expect(screen.queryByText("晨曲")).toBeNull();
    expect(screen.getByText("b.flac")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.show_all") }));
    expect(screen.getByText("晨曲")).toBeTruthy();

    useTools.setState({ pending: null, pendingError: "", pendingLoading: true, folder: "" });
    rerender(<PendingView />);
    expect(screen.getByText(t("ui.common.reading_inbox_folders"))).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_preview_results_yet"))).toBeNull();

    useTools.setState({ pending: null, pendingError: "", pendingLoading: false, folder: "" });
    rerender(<PendingView />);
    expect(screen.getByText(t("ui.common.no_preview_results_yet"))).toBeTruthy();

    useTools.setState({ pending: { items: [], summary: { total: 0, inbox_total: 0, ready: 0, conflicts: 0, uncertain: 0 } }, pendingError: "", pendingLoading: false, folder: "" });
    rerender(<PendingView />);
    expect(screen.getByText(t("ui.common.no_intake_ready_tracks_in"))).toBeTruthy();

    useTools.setState({ pending: pending([rowA]), pendingError: "待整理目录不可读", pendingLoading: false, folder: "" });
    rerender(<PendingView />);
    expect(screen.getByText("待整理目录不可读")).toBeTruthy();
  });

  it("展示冲突、读取失败、随行文件与不可入库徽标；只读访客隐藏全部写操作", () => {
    render(<PendingView />);
    expect(screen.getByText("扫描提示一")).toBeTruthy();
    expect(screen.getByText("冲突：同名文件")).toBeTruthy();
    expect(screen.getByText(t("ui.common.needs_confirmation"))).toBeTruthy();
    expect(screen.getByText(t("ui.common.with_companion_files"))).toBeTruthy();
    expect(screen.getByText(t("ui.common.read_failed"))).toBeTruthy();
    expect(screen.getByText("疑似扩展名与实际格式不符")).toBeTruthy();
    expect(screen.getAllByText(t("ui.common.cannot_intake")).length).toBe(2);
    expect(screen.getByText("b.flac")).toBeTruthy();
    expect(screen.getAllByText(/未知歌手 · 未识别专辑/).length).toBeGreaterThanOrEqual(2);

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    cleanup();
    render(<PendingView />);
    expect(screen.queryByRole("button", { name: t("ui.common.start_organizing") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.edit_tags_2") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.ingest") })).toBeNull();
    expect(screen.getByRole("button", { name: t("ui.common.preview_organize") })).toBeTruthy();
    expect(screen.getByRole("heading", { name: t("ui.common.pending_files") })).toBeTruthy();
  });

  it("支持单选、全选与取消全选，批量改标签后关闭并清空选择", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/organize/tags/batch" && init?.method === "POST") return jsonResponse(200, { ok: true, updated: 1 });
      if (String(input).startsWith("/api/organize/preview")) return jsonResponse(200, pending());
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    fireEvent.click(screen.getByRole("checkbox", { name: t("ui.common.select", { name: "晨曲" }) }));
    expect(screen.getByRole("button", { name: "批量改标签（1）" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "批量改标签（1）" }));
    expect(screen.getByText(t("ui.common.batch_edit_tags_2"))).toBeTruthy();
    fireEvent.change(screen.getByLabelText(/专辑$/), { target: { value: "合辑" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(screen.queryByText(t("ui.common.batch_edit_tags_2"))).toBeNull());
    const call = fetchMock.mock.calls.find(([u]) => String(u) === "/api/organize/tags/batch");
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ srcs: ["/inbox/a.flac"], album: "合辑" });
    expect(screen.getByRole("button", { name: t("ui.common.batch_edit_tags") }).hasAttribute("disabled")).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.select_all") }));
    expect(screen.getByRole("button", { name: t("ui.common.deselect_all") })).toBeTruthy();
    expect(screen.getByRole("button", { name: "批量改标签（4）" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.deselect_all") }));
    expect(screen.getByRole("button", { name: t("ui.common.select_all") })).toBeTruthy();
  });

  it("开始整理：选中文件夹时只提交该目录范围，未选时提交整个待整理目录", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/organize/run" && init?.method === "POST") return jsonResponse(200, { ok: true });
      if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending());
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    useTools.setState({ folder: "/inbox" });
    await waitFor(() => expect(screen.getByText("/inbox")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.start_organizing") }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([u]) => String(u) === "/api/organize/run");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({ folder: "/inbox" });
    });

    useTools.setState({ folder: "" });
    fetchMock.mockClear();
    await waitFor(() => expect((screen.getByRole("button", { name: t("ui.common.start_organizing") }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.start_organizing") }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([u]) => String(u) === "/api/organize/run");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({});
    });
  });

  it("开始整理提交整批任务，失败时提示错误", async () => {
    let fail = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/organize/run" && init?.method === "POST") {
        if (fail) return jsonResponse(500, { error: "整理队列已满", code: "server" });
        return jsonResponse(200, { ok: true });
      }
      if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending());
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.start_organizing") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已开始整理，进度见任务条")).toBe(true));
    expect(fetchMock.mock.calls.some(([u]) => String(u).startsWith("/api/organize/preview"))).toBe(true);

    fail = true;
    useUi.setState({ toasts: [] });
    await waitFor(() => expect((screen.getByRole("button", { name: t("ui.common.start_organizing") }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.start_organizing") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("整理队列已满"))).toBe(true));
  });

  it("改标签打开预填表单并提交单首组织标签接口", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/organize/tags" && init?.method === "POST") return jsonResponse(200, { ok: true, in_library: false });
      if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending());
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    fireEvent.click(screen.getAllByRole("button", { name: t("ui.common.edit_tags_2") })[0]);
    expect(screen.getByText(t("ui.common.edit_tags_3"))).toBeTruthy();
    expect((screen.getByLabelText(/标题/) as HTMLInputElement).value).toBe("晨曲");
    expect((screen.getByLabelText(/演唱者/) as HTMLInputElement).value).toBe("歌手甲");
    expect((screen.getByLabelText(/专辑$/) as HTMLInputElement).value).toBe("专辑甲");

    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "晨曲新版" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(screen.queryByText(t("ui.common.edit_tags_3"))).toBeNull());
    const call = fetchMock.mock.calls.find(([u]) => String(u) === "/api/organize/tags");
    const body = JSON.parse(String(call?.[1]?.body));
    expect(body.src).toBe("/inbox/a.flac");
    expect(body.title).toBe("晨曲新版");
    expect(body.artist).toBeUndefined();
  });

  it("改路径弹窗使用自定义目标路径入库并刷新预览", async () => {
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/organize/one" && init?.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        return jsonResponse(200, { status: "placed" });
      }
      if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending());
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    fireEvent.click(screen.getAllByRole("button", { name: t("ui.common.change_path") })[0]);
    expect(screen.getByText(t("ui.common.intake_target_path"))).toBeTruthy();
    const input = screen.getByDisplayValue("/music/pop/a.flac") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "/music/新目录/a.flac" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.intake_to_this_path") }));
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toEqual({ src: "/inbox/a.flac", dst: "/music/新目录/a.flac" });
    expect(screen.queryByText(t("ui.common.intake_target_path"))).toBeNull();
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已入库一首")).toBe(true));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u).startsWith("/api/organize/preview"))).toBe(true));
  });

  it("改路径入库失败时保留弹窗和自定义路径，成功后才关闭", async () => {
    let respondFailed = true;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/organize/one" && init?.method === "POST") {
        return respondFailed ? jsonResponse(400, { status: "failed", error: "入库失败", code: "failed" }) : jsonResponse(200, { status: "placed" });
      }
      if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending([rowA]));
      return jsonResponse(200, {});
    }));

    render(<PendingView />);
    fireEvent.click(screen.getAllByRole("button", { name: t("ui.common.change_path") })[0]);
    const input = screen.getByDisplayValue("/music/pop/a.flac") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "/music/新目录/a.flac" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.intake_to_this_path") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err")).toBe(true));
    expect(screen.getByText(t("ui.common.intake_target_path"))).toBeTruthy();
    expect((screen.getByDisplayValue("/music/新目录/a.flac") as HTMLInputElement).value).toBe("/music/新目录/a.flac");

    respondFailed = false;
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.intake_to_this_path") }));
    await waitFor(() => expect(screen.queryByText(t("ui.common.intake_target_path"))).toBeNull());
  });

  it("单条入库按 placed/skipped/failed/未知与请求异常给出对应提示", async () => {
    const cases = [
      { response: { status: "placed" }, toast: { kind: "ok", text: "已入库一首" } },
      { response: { status: "skipped" }, toast: { kind: "warn", text: "这首已跳过，文件未移动" } },
      { response: { status: "failed" }, toast: { kind: "err", text: "入库失败" } },
      { response: { status: "weird" }, toast: { kind: "warn", text: "入库结果不明，请人工确认" } },
    ];
    for (const item of cases) {
      const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/organize/one" && init?.method === "POST") return jsonResponse(200, item.response);
        if (url.startsWith("/api/organize/preview")) return jsonResponse(200, pending([rowA]));
        return jsonResponse(200, {});
      });
      vi.stubGlobal("fetch", fetchMock);
      setPending([rowA]);
      useUi.setState({ toasts: [] });
      render(<PendingView />);
      fireEvent.click(screen.getByRole("button", { name: t("ui.common.ingest") }));
      await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === item.toast.kind && x.text === item.toast.text)).toBe(true));
      cleanup();
    }

    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/organize/one" && init?.method === "POST") {
        return jsonResponse(500, { error: "入库接口失败", code: "server" });
      }
      return jsonResponse(200, {});
    }));
    setPending([rowA]);
    useUi.setState({ toasts: [] });
    render(<PendingView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.ingest") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("入库接口失败"))).toBe(true));
  });
});