// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { useAuth } from "../stores/auth";
import { useTools } from "../stores/tools";
import { useUi } from "../stores/ui";
import IntakeView from "./IntakeView";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const item = {
  id: "i1",
  title: "晨曲",
  artist: "测试歌手",
  path: "/music/old.flac",
  status: "placed",
  review: "",
};

function mockMoveFetch(moveBody: unknown) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method || "GET").toUpperCase();
    if (url.startsWith("/api/intake/recent")) {
      return jsonResponse(200, { items: [item], total: 1, queue: 1, confirmed: 0 });
    }
    if (url === "/api/intake/move" && method === "POST") return jsonResponse(200, moveBody);
    return jsonResponse(200, {});
  });
}

async function submitMove(dst: string) {
  fireEvent.click(screen.getByRole("button", { name: t("改路径") }));
  fireEvent.change(screen.getByDisplayValue("/music/old.flac"), { target: { value: dst } });
  fireEvent.click(screen.getByRole("button", { name: t("移动") }));
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("en");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  useTools.setState({
    intake: { items: [item], total: 1, queue: 1, confirmed: 0 },
    intakeScope: "pending",
    intakeError: "",
    intakeLoading: false,
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useTools.setState({ intake: null, intakeError: "", intakeLoading: false });
});

describe("IntakeView 改路径结果反馈", () => {
  it("未落位时按失败提示本地化原因，并保留弹窗可继续修改", async () => {
    const fetchMock = mockMoveFetch({
      status: "failed",
      note: "目标解析后不在音乐库根目录内（疑似软链指向库外），未落位",
      note_code: "organize_target_outside_root",
      dst: "/music/outside.flac",
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<IntakeView />);
    await submitMove("/outside/new.flac");

    await waitFor(() => {
      expect(useUi.getState().toasts.length).toBeGreaterThan(0);
    });
    const toast = useUi.getState().toasts[0];
    expect(toast.kind).toBe("err");
    expect(toast.text).toContain("outside the library root");
    expect(screen.getByDisplayValue("/outside/new.flac")).toBeTruthy();

    const postCall = fetchMock.mock.calls.find(([u, i]) => String(u) === "/api/intake/move" && i?.method === "POST");
    expect(JSON.parse(String(postCall?.[1]?.body))).toEqual({ id: "i1", dst: "/outside/new.flac" });
  });

  it("落位成功时按 note_code 本地化提示并关闭弹窗", async () => {
    vi.stubGlobal(
      "fetch",
      mockMoveFetch({
        ok: true,
        status: "placed",
        note: "路径已改为 new.flac",
        note_code: "intake_note_repathed",
        note_params: { name: "new.flac" },
        dst: "/music/new.flac",
      }),
    );

    render(<IntakeView />);
    await submitMove("/music/new.flac");

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    const toast = useUi.getState().toasts.find((x) => x.kind === "ok");
    expect(toast?.text).toBe("Path changed: new.flac");
  });

  it("有更多记录时显示已加载数量并可继续加载", async () => {
    const second = { ...item, id: "i2", title: "夜曲" };
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/intake/recent")) {
        if (url.includes("offset=1")) {
          return jsonResponse(200, { items: [second], total: 2, has_more: false, queue: 2, confirmed: 0 });
        }
        return jsonResponse(200, { items: [item], total: 2, has_more: true, queue: 2, confirmed: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    useTools.setState({
      intake: { items: [item], total: 2, has_more: true, queue: 2, confirmed: 0 },
      intakeScope: "pending",
      intakeError: "",
      intakeLoading: false,
    });

    render(<IntakeView />);
    expect(screen.getByText(/Showing 1 of 2/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Load more/ }));

    await waitFor(() => expect(screen.getByText("夜曲")).toBeTruthy());
    const urls = fetchMock.mock.calls.map(([u]) => String(u));
    expect(urls.some((u) => u.includes("offset=1"))).toBeTruthy();
  });

  it("加载更多按 id 去重并更新已显示数量", async () => {
    const second = { ...item, id: "i2", title: "夜曲" };
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/intake/recent")) {
        if (url.includes("offset=1")) {
          return jsonResponse(200, {
            items: [item, second],
            total: 3,
            has_more: true,
            queue: 2,
            confirmed: 0,
          });
        }
        return jsonResponse(200, { items: [item], total: 3, has_more: true, queue: 2, confirmed: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    useTools.setState({
      intake: { items: [item], total: 3, has_more: true, queue: 2, confirmed: 0 },
      intakeScope: "pending",
      intakeError: "",
      intakeLoading: false,
    });

    render(<IntakeView />);
    fireEvent.click(screen.getByRole("button", { name: /Load more/ }));

    await waitFor(() => expect(screen.getByText("夜曲")).toBeTruthy());
    expect(screen.getAllByText("晨曲")).toHaveLength(1);
    expect(screen.getByText(/Showing 2 of 3/)).toBeTruthy();
  });
});