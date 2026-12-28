// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import TagEditorModal from "./TagEditorModal";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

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

describe("TagEditorModal 入库前标签编辑", () => {
  it("单首模式只提交改动字段，已入库曲目提示索引已同步", async () => {
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse(200, { ok: true, in_library: true });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onSaved = vi.fn();

    render(<TagEditorModal mode="single" src="/inbox/a.flac" initial={{ title: "旧标题", artist: "旧歌手" }} onClose={onClose} onSaved={onSaved} />);
    expect(screen.getByText(t("ui.common.edit_tags_3"))).toBeTruthy();
    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));

    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toEqual({ src: "/inbox/a.flac", title: "新标题" });
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "标签已写入，曲库索引已同步")).toBe(true);
  });

  it("单首部分完成时提示索引未同步并刷新列表，不关闭弹窗", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { ok: false, partial: true, written: true, in_library: true, aborted: "manual_write_lease_expired" }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onSaved = vi.fn();

    render(<TagEditorModal mode="single" src="/inbox/a.flac" initial={{ title: "旧标题" }} onClose={onClose} onSaved={onSaved} />);
    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));

    await waitFor(() =>
      expect(
        useUi.getState().toasts.some(
          (x) => x.kind === "err" && x.text === "标签已写入，但写入排队超时，曲库索引未同步，请重新预检或扫描",
        ),
      ).toBe(true),
    );
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(onClose).not.toHaveBeenCalled();
  });

  it("单首没有改动或缺少源文件时给出对应提示，不发送请求", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(<TagEditorModal mode="single" src="/inbox/a.flac" initial={{ title: "旧标题" }} onClose={() => undefined} onSaved={() => undefined} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "标签没有变化")).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
    unmount();

    useUi.setState({ toasts: [] });
    render(<TagEditorModal mode="single" initial={{ title: "旧标题" }} onClose={() => undefined} onSaved={() => undefined} />);
    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text === "缺少要修改的文件")).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("单首模式支持未入库成功文案与请求异常提示", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { ok: true, in_library: false }));
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(
      <TagEditorModal mode="single" src="/inbox/a.flac" initial={{ title: "旧标题" }} successNote="已保存，重新预览生效" onClose={() => undefined} onSaved={() => undefined} />,
    );
    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已保存，重新预览生效")).toBe(true));
    unmount();

    useUi.setState({ toasts: [] });
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(500, { error: "标签接口不可用", code: "server" })));
    render(<TagEditorModal mode="single" src="/inbox/a.flac" initial={{ title: "旧标题" }} onClose={() => undefined} onSaved={() => undefined} />);
    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("标签接口不可用"))).toBe(true));
  });

  it("批量模式只展示公共字段，空值与未选曲目分别拦截", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const { unmount } = render(<TagEditorModal mode="batch" srcs={["/inbox/a.flac", "/inbox/b.flac"]} onClose={() => undefined} onSaved={() => undefined} />);
    expect(screen.getByText(t("ui.common.batch_edit_tags_2"))).toBeTruthy();
    expect(screen.getByText("已选 2 首")).toBeTruthy();
    expect(screen.queryByLabelText(/标题/)).toBeNull();
    expect(screen.queryByLabelText(/曲号/)).toBeNull();
    expect(screen.getByLabelText(/演唱者/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "没有填写要修改的标签")).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
    unmount();

    useUi.setState({ toasts: [] });
    render(<TagEditorModal mode="batch" srcs={[]} initial={{ album: "专辑名" }} onClose={() => undefined} onSaved={() => undefined} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text === "没有选中要修改的曲目")).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("批量提交 trim 公共字段，并区分成功、取消与部分失败", async () => {
    const bodies: unknown[] = [];
    const responses = [
      { ok: true, updated: 3, failed: 0, skipped: 1 },
      { canceled: true, updated: 1, skipped: 2 },
      { ok: false, updated: 1, failed: 2, errors: ["文件被占用"] },
    ];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse(200, responses.shift());
    });
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    const onClose = vi.fn();

    const { unmount } = render(
      <TagEditorModal mode="batch" srcs={["/inbox/a.flac", "/inbox/b.flac", "/inbox/c.flac"]} onClose={onClose} onSaved={onSaved} />,
    );
    fireEvent.change(screen.getByLabelText(/专辑$/), { target: { value: " 合辑 " } });
    fireEvent.change(screen.getByLabelText(/年份/), { target: { value: "2026" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(bodies[0]).toEqual({
      srcs: ["/inbox/a.flac", "/inbox/b.flac", "/inbox/c.flac"],
      album: "合辑",
      year: "2026",
    });
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "已批量写入 3 首")).toBe(true);
    unmount();

    useUi.setState({ toasts: [] });
    const view2 = render(<TagEditorModal mode="batch" srcs={["/inbox/a.flac"]} initial={{ album: "专辑" }} onClose={onClose} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "warn" && x.text === "已取消：已写入 1 首，2 首未处理")).toBe(true));
    view2.unmount();

    useUi.setState({ toasts: [] });
    render(<TagEditorModal mode="batch" srcs={["/inbox/a.flac"]} initial={{ album: "专辑" }} onClose={onClose} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.save_tags") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text === "已写入 1 首，2 首失败：文件被占用")).toBe(true));
  });
});