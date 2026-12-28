// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CueItem } from "../api/types";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import CueView from "./CueView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const splitItem = {
  cue: "/inbox/整轨专辑.cue",
  audio: "/inbox/整轨专辑.flac",
  tracks: 3,
  mode: "split",
  out_dir: "",
} as unknown as CueItem;

const tagItem = {
  cue: "/music/单曲专辑.cue",
  mode: "tag",
} as unknown as CueItem;

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useTools.setState({ cueItems: [splitItem, tagItem], cueDir: "", cueError: "", cueLoading: false });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useTools.setState({ cueItems: [], cueDir: "", cueError: "", cueLoading: false });
});

describe("CueView 音轨分割", () => {
  it("空列表展示引导，读取失败时展示错误而不是空状态", () => {
    useTools.setState({ cueItems: [], cueError: "" });
    const { rerender } = render(<CueView />);
    expect(screen.getByText(t("ui.common.no_image_track_cue_found"))).toBeTruthy();

    useTools.setState({ cueItems: [], cueError: "CUE 目录不可读" });
    rerender(<CueView />);
    expect(screen.getByText("CUE 目录不可读")).toBeTruthy();
    expect(screen.queryByText(t("ui.common.no_image_track_cue_found"))).toBeNull();
  });

  it("修改输出目录并确认分割后，提交完整载荷并刷新列表", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/cue/split" && init?.method === "POST") return jsonResponse(200, { ok: true });
      if (url === "/api/cue/list") {
        return jsonResponse(200, { items: [splitItem, tagItem] });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(true);

    render(<CueView />);
    expect(screen.getByText("3 首")).toBeTruthy();
    expect(screen.getByText(t("ui.common.one_track_per_file"))).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText(t("ui.common.defaults_to_cue_folder")), {
      target: { value: " /music/out " },
    });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.split") }));

    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/cue/split")).toBe(true));
    const splitCall = fetchMock.mock.calls.find(([u]) => String(u) === "/api/cue/split");
    expect(JSON.parse(String(splitCall?.[1]?.body))).toEqual({
      cue: "/inbox/整轨专辑.cue",
      audio: "/inbox/整轨专辑.flac",
      out_dir: "/music/out",
    });
    expect(confirmSpy).toHaveBeenCalledWith(expect.stringContaining("整轨专辑.cue"));
    await waitFor(() => expect(fetchMock.mock.calls.filter(([u]) => String(u) === "/api/cue/list").length).toBe(1));
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已开始分割，进度见任务条")).toBe(true);
  });

  it("取消确认不提交，分割失败显示错误提示", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/cue/split" && init?.method === "POST") {
        return jsonResponse(500, { error: "磁盘只读", code: "server" });
      }
      return jsonResponse(200, { items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(false);

    render(<CueView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.split") }));
    expect(fetchMock).not.toHaveBeenCalledWith("/api/cue/split", expect.anything());

    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.split") }));
    await waitFor(() => {
      expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("磁盘只读"))).toBe(true);
    });
    expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/cue/list")).toBe(false);
  });

  it("一轨一文件只提供写标签，缺整轨音频禁用分割；只读访客隐藏全部写操作", async () => {
    useTools.setState({
      cueItems: [{ ...splitItem, audio: "" }],
      cueDir: "",
      cueError: "",
      cueLoading: false,
    });
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/cue/tag" && init?.method === "POST") return jsonResponse(200, { ok: true });
      return jsonResponse(200, { items: [tagItem] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const { rerender } = render(<CueView />);
    expect(screen.getByRole("button", { name: t("ui.common.split") }).hasAttribute("disabled")).toBe(true);
    expect(screen.queryByRole("button", { name: t("ui.common.write_tags") })).toBeNull();

    useTools.setState({ cueItems: [tagItem], cueDir: "", cueError: "", cueLoading: false });
    rerender(<CueView />);
    expect(screen.queryByRole("button", { name: t("ui.common.split") })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags") }));
    await waitFor(() => expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/cue/tag")).toBe(true));
    expect(JSON.parse(String(fetchMock.mock.calls.find(([u]) => String(u) === "/api/cue/tag")?.[1]?.body))).toEqual({
      cue: "/music/单曲专辑.cue",
    });

    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    useTools.setState({ cueItems: [splitItem, tagItem], cueDir: "", cueError: "", cueLoading: false });
    rerender(<CueView />);
    expect(screen.queryByRole("button", { name: t("ui.common.split") })).toBeNull();
    expect(screen.queryByRole("button", { name: t("ui.common.write_tags") })).toBeNull();
    expect(screen.queryByPlaceholderText(t("ui.common.defaults_to_cue_folder"))).toBeNull();
  });
});