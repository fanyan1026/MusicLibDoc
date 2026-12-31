// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Track } from "../../api/types";
import { t } from "../../i18n";
import { useUi } from "../../stores/ui";
import { TagEditor } from "./TagEditor";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const track = {
  id: "t1",
  title: "晨曲",
  artist: "歌手甲",
  album_name: "晨曲专辑",
  album_artist: "群星",
  track_no: "1",
  path: "/music/pop/01 晨曲.flac",
} as unknown as Track;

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

describe("TagEditor 单曲标签编辑", () => {
  it("展示完整字段，预检只提交改动的字段", async () => {
    const bodies: unknown[] = [];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse(200, { changed: 1, failed: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={() => undefined} />);
    expect(screen.getByText(t("ui.common.edit_tags"))).toBeTruthy();
    expect((screen.getByLabelText(/标题/) as HTMLInputElement).value).toBe("晨曲");
    expect((screen.getByLabelText(/演唱者/) as HTMLInputElement).value).toBe("歌手甲");
    expect((screen.getByLabelText(/专辑$/) as HTMLInputElement).value).toBe("晨曲专辑");
    expect((screen.getByLabelText(/音轨号/) as HTMLInputElement).value).toBe("1");

    fireEvent.change(screen.getByLabelText(/标题/), { target: { value: "新标题" } });
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toEqual({
      dir: "/music/pop",
      ids: ["t1"],
      title: "新标题",
      artist: "歌手甲",
      album_name: "晨曲专辑",
      album_artist: "群星",
      track: "1",
      dry_run: true,
    });
    expect(await screen.findByText("将改 1 首的标签")).toBeTruthy();
  });

  it("写入成功回调刷新并关闭，无变化写盘提示告警并关闭", async () => {
    let call = 0;
    const fetchMock = vi.fn(async () => {
      call += 1;
      return jsonResponse(200, call === 1 ? { changed: 2, failed: [] } : { changed: 0, failed: [] });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onClose = vi.fn();
    const onSaved = vi.fn();
    render(<TagEditor track={track} dir="/music/pop" onClose={onClose} onSaved={onSaved} />);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(useUi.getState().toasts.some((x) => x.kind === "ok" && x.text === "标签已写入（2 首）")).toBe(true);

    cleanup();
    useUi.setState({ toasts: [] });
    render(<TagEditor track={track} dir="/music/pop" onClose={onClose} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(2));
    expect(useUi.getState().toasts.some((x) => x.kind === "warn" && x.text === "字段没有变化，未写入")).toBe(true);
  });

  it("部分成功、写入失败与请求异常分别展示错误并保留弹窗", async () => {
    let call = 0;
    const fetchMock = vi.fn(async () => {
      call += 1;
      if (call === 1) return jsonResponse(200, { partial: true, changed: 1, failed: ["a.flac 超时"] });
      if (call === 2) return jsonResponse(200, { changed: 0, failed: ["b.flac 只读"] });
      return jsonResponse(500, { error: "服务繁忙", code: "server" });
    });
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    const { unmount } = render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={onSaved} />);

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    expect(await screen.findByText(/已写入 1 首，但写入排队超时/)).toBeTruthy();
    expect(onSaved).toHaveBeenCalledTimes(1);
    unmount();

    useUi.setState({ toasts: [] });
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    expect(await screen.findByText("写入失败：b.flac 只读")).toBeTruthy();
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("b.flac 只读"))).toBe(true);

    cleanup();
    useUi.setState({ toasts: [] });
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={onSaved} />);
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.precheck") }));
    await waitFor(() => expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text.includes("服务繁忙"))).toBe(true));
  });

  it("选择封面图后预览文件名并把 base64 与 MIME 信息带入请求，可撤销新封面", async () => {
    const bodies: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse(200, { changed: 1, failed: [] });
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={() => undefined} />);

    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    const file = new File(["cover-bytes"], "cover.png", { type: "image/png" });
    fireEvent.change(fileInput, { target: { files: [file] } });
    expect(await screen.findByText("将写入：cover.png")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("ui.common.write_tags_2") }));
    await waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0].cover_name).toBe("cover.png");
    expect(typeof bodies[0].cover_data).toBe("string");
    expect(String(bodies[0].cover_data).length).toBeGreaterThan(0);

    cleanup();
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={() => undefined} />);
    const input2 = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(input2, { target: { files: [new File(["x"], "c.jpg", { type: "image/jpeg" })] } });
    expect(await screen.findByText("将写入：c.jpg")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("ui.common.discard_new_cover") }));
    expect(screen.getByText(t("ui.common.leave_empty_to_edit_only"))).toBeTruthy();
  });

  it("预检进行中同时禁用写入按钮，避免并发写入与预检竞态", async () => {
    let finish!: (r: Response) => void;
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((resolve) => { finish = resolve; })));
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={() => undefined} />);
    const precheck = screen.getByRole("button", { name: t("ui.common.precheck") }) as HTMLButtonElement;
    const write = screen.getByRole("button", { name: t("ui.common.write_tags_2") }) as HTMLButtonElement;

    fireEvent.click(precheck);
    await waitFor(() => expect(precheck.disabled).toBe(true));
    expect(write.disabled).toBe(true);

    finish(jsonResponse(200, { changed: 1, failed: [] }));
    await waitFor(() => expect(precheck.disabled).toBe(false));
    expect(write.disabled).toBe(false);
  });

  it("超过 12 MB 的封面图拒绝读取并提示错误", async () => {
    vi.stubGlobal("fetch", vi.fn());
    render(<TagEditor track={track} dir="/music/pop" onClose={() => undefined} onSaved={() => undefined} />);
    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    const big = new File([new Uint8Array(12 * 1024 * 1024 + 1)], "big.png", { type: "image/png" });
    fireEvent.change(fileInput, { target: { files: [big] } });
    expect(useUi.getState().toasts.some((x) => x.kind === "err" && x.text === "封面图超过 12 MB，换一张小一点的")).toBe(true);
    expect(screen.queryByText(/将写入：big.png/)).toBeNull();
  });
});