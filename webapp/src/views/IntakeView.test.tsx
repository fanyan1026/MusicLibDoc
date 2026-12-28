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
  fireEvent.click(screen.getByRole("button", { name: t("ui.common.change_path") }));
  fireEvent.change(screen.getByDisplayValue("/music/old.flac"), { target: { value: dst } });
  fireEvent.click(screen.getByRole("button", { name: t("ui.common.move") }));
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

  it("旧文件仍在时用警告提示，而不是绿色成功", async () => {
    vi.stubGlobal(
      "fetch",
      mockMoveFetch({
        ok: true,
        status: "placed",
        note: "路径已改：new.flac；音频已落位，但写入排队超时，随行文件未复制且源文件未删除",
        note_code: "manual_write_lease_expired",
        old_source_kept: true,
        dst: "/music/new.flac",
      }),
    );

    render(<IntakeView />);
    await submitMove("/music/new.flac");

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    const warn = useUi.getState().toasts.find((x) => x.kind === "warn");
    expect(warn?.text).toBe(
      "The audio file was placed, but the write queue timed out before cleanup finished. Check the old folder and remove any leftover files manually.",
    );
    expect(useUi.getState().toasts.some((x) => x.kind === "ok")).toBe(false);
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

  it("未知大小的入库条目显示大小未知与确认撤销，且只确认一次", async () => {
    const unknown = { ...item, size: 0, size_unknown: true };
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/intake/recent")) {
        return jsonResponse(200, { items: [unknown], total: 1, queue: 1, confirmed: 0 });
      }
      if (url === "/api/intake/revert") {
        bodies.push(JSON.parse(String(init?.body)));
        return jsonResponse(200, { ok: true, note: "已撤销" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(true);
    useTools.setState({
      intake: { items: [unknown], total: 1, queue: 1, confirmed: 0 },
      intakeScope: "pending",
      intakeError: "",
      intakeLoading: false,
    });
    render(<IntakeView />);
    expect(screen.getByText("Size unknown")).toBeTruthy();
    expect(screen.queryByText("0 B")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Confirm undo" }));
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(confirmSpy).toHaveBeenCalledWith(t("ui.common.this_intake_record_is_from"));
    expect(bodies[0]).toEqual({ id: "i1", confirm: true });
  });

  it("撤销成功但随行文件未退回时用 warning 展示备注", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url.startsWith("/api/intake/recent")) {
        return jsonResponse(200, { items: [item], total: 1, queue: 1, confirmed: 0 });
      }
      if (url === "/api/intake/revert" && method === "POST") {
        return jsonResponse(200, {
          ok: true,
          note: "已撤销，但源歌词还在，库内歌词未退回",
          note_parts: [
            { note_code: "intake_undo_returned", note_params: { name: "old.flac" } },
            { note_code: "intake_undo_sidecars_kept", note_params: { n: 1 } },
          ],
          sidecars_kept: 1,
        });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(window, "confirm").mockReturnValue(true);

    render(<IntakeView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.undo") }));

    await waitFor(() => expect(useUi.getState().toasts.length).toBeGreaterThan(0));
    const toast = useUi.getState().toasts[0];
    expect(toast.kind).toBe("warn");
    expect(toast.text).toContain("source lyrics");
    expect(toast.text).toContain("old.flac");
  });

  it("旧账本缺少指纹时按可确认撤销二次确认并带 confirm 重发", async () => {
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url.startsWith("/api/intake/recent")) {
        return jsonResponse(200, { items: [item], total: 1, queue: 1, confirmed: 0 });
      }
      if (url === "/api/intake/revert" && method === "POST") {
        const body = JSON.parse(String(init?.body));
        bodies.push(body);
        if (body.confirm !== true) {
          return jsonResponse(409, {
            code: "revert_needs_confirm",
            error: "这条入库记录缺少指纹，确认后仍可撤销",
            params: { confirmable: true },
          });
        }
        return jsonResponse(200, { ok: true, note: "已撤销" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(true);

    render(<IntakeView />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.undo") }));

    await waitFor(() => expect(bodies.length).toBe(2));
    expect(bodies).toEqual([{ id: "i1", confirm: false }, { id: "i1", confirm: true }]);
    expect(confirmSpy).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "ok")).toBe(true));
  });

  it("加载更多时历史无 id 条目按 src/dst/at 区分，不再被空 key 过滤", async () => {
    const legacy1 = { ...item, id: undefined, src: "/music/a.flac", dst: undefined, at: 1, title: "旧一" };
    const legacy2 = { ...item, id: undefined, src: "/music/b.flac", dst: undefined, at: 2, title: "旧二" };
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/intake/recent")) {
        if (url.includes("offset=1")) {
          return jsonResponse(200, { items: [legacy1, legacy2], total: 2, has_more: false, queue: 2, confirmed: 0 });
        }
        return jsonResponse(200, { items: [legacy1], total: 2, has_more: true, queue: 2, confirmed: 0 });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);
    useTools.setState({
      intake: { items: [legacy1], total: 2, has_more: true, queue: 2, confirmed: 0 },
      intakeScope: "pending",
      intakeError: "",
      intakeLoading: false,
    });

    render(<IntakeView />);
    fireEvent.click(screen.getByRole("button", { name: /Load more/ }));

    await waitFor(() => expect(screen.getByText("旧二")).toBeTruthy());
    expect(screen.getAllByText("旧一")).toHaveLength(1);
    expect(screen.getByText("2 records · 2 pending · 0 confirmed")).toBeTruthy();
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

  it("服务端标了 transient 的失败补一句可重试", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url.startsWith("/api/intake/recent")) {
        return jsonResponse(200, { items: [item], total: 1, queue: 1, confirmed: 0 });
      }
      if (url === "/api/intake/move" && method === "POST") {
        return jsonResponse(409, { error: "organize busy", code: "organize_busy", kind: "transient" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<IntakeView />);
    await submitMove("/music/new.flac");

    await waitFor(() => expect(useUi.getState().toasts.length).toBeGreaterThan(0));
    const toast = useUi.getState().toasts[0];
    expect(toast.kind).toBe("err");
    expect(toast.text.endsWith(t("ui.common.retry_in_moment"))).toBe(true);
  });

  it("未登记分类的失败不加可重试提示", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url.startsWith("/api/intake/recent")) {
        return jsonResponse(200, { items: [item], total: 1, queue: 1, confirmed: 0 });
      }
      if (url === "/api/intake/move" && method === "POST") {
        return jsonResponse(400, { error: "organize target outside root", code: "organize_target_outside_root" });
      }
      return jsonResponse(200, {});
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<IntakeView />);
    await submitMove("/outside/new.flac");

    await waitFor(() => expect(useUi.getState().toasts.length).toBeGreaterThan(0));
    const toast = useUi.getState().toasts[0];
    expect(toast.kind).toBe("err");
    expect(toast.text).not.toContain(t("ui.common.retry_in_moment"));
  });
});