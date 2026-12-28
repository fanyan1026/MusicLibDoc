// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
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

const row = {
  src: "/inbox/a.flac",
  dst: "/music/a.flac",
  title: "晨曲",
  artist: "测试歌手",
  album: "测试专辑",
};

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useTools.setState({
    pending: {
      items: [row],
      summary: { total: 1, inbox_total: 5, ready: 4, conflicts: 1, uncertain: 0, truncated: true },
    },
    pendingError: "",
    pendingLoading: false,
    folder: "",
  });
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

describe("PendingView 预览与入库", () => {
  it("预览截断时明确提示只列出前几首、开始整理仍处理全部曲目", () => {
    render(<PendingView />);
    expect(screen.getByText(/预览只列出前 1 首，点「开始整理」仍会处理待整理目录里的全部 5 首/)).toBeTruthy();
    expect(screen.getByText(/待整理目录共 5 首，当前仅预览前 1 首/)).toBeTruthy();
  });

  it("错扩展名文件按读取错误展示，不冒充缺标签", () => {
    useTools.setState({
      pending: {
        items: [{ ...row, dst: "", blocked: true, read_error_code: "format_mismatch", reason: "音频读取失败" }],
        summary: { total: 1, inbox_total: 1, ready: 0, conflicts: 0, uncertain: 0 },
      },
      pendingError: "",
      pendingLoading: false,
      folder: "",
    });
    render(<PendingView />);
    expect(screen.getByText("疑似扩展名与实际格式不符")).toBeTruthy();
    const ingest = screen.getByRole("button", { name: "入库" });
    expect(ingest.getAttribute("title")).toContain("疑似扩展名与实际格式不符，无法入库");
    expect(screen.queryByText("这首缺少标签，先改标签并重新预览后再入库")).toBeNull();
  });

  it("同一行入库请求挂起时重复点击只发一次请求", async () => {
    const posts: unknown[] = [];
    let release = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url === "/api/organize/one" && method === "POST") {
        posts.push(JSON.parse(String(init?.body)));
        await gate;
        return jsonResponse(200, { status: "placed" });
      }
      if (url.startsWith("/api/organize/preview")) {
        return jsonResponse(200, {
          items: [row],
          summary: { total: 1, inbox_total: 5, ready: 4, conflicts: 1, uncertain: 0, truncated: true },
        });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<PendingView />);
    const btn = screen.getByRole("button", { name: t("ui.common.ingest") }) as HTMLButtonElement;
    fireEvent.click(btn);
    fireEvent.click(btn);
    await waitFor(() => expect(posts.length).toBe(1));
    expect(btn.disabled).toBe(true);

    release();
    await waitFor(() => expect(btn.disabled).toBe(false));
    expect(posts.length).toBe(1);
  });
});