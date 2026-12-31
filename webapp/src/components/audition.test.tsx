// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  mediaUrl: vi.fn((p: string) => p),
}));
vi.mock("../api/client", () => api);

import { useAuth } from "../stores/auth";
import { useUi } from "../stores/ui";
import { TrackAudition } from "./audition";

function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  let reject: (e: Error) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const lrcText = [
  "[ti:晨曲]",
  "[ar:歌手甲]",
  "[00:01.50]第一句",
  "[00:03.00]第二句",
  "[00:05.25]第三句",
].join("\n");

function mockRaw(text: string | null, overlays: unknown = null) {
  api.get.mockImplementation((url: string) => {
    if (url.startsWith("/api/lyrics?")) {
      if (overlays instanceof Error) return Promise.reject(overlays);
      return Promise.resolve(overlays);
    }
    if (url.startsWith("/api/lrc/edit?")) {
      if (text === null) return Promise.reject(new Error("无原始歌词"));
      return Promise.resolve({ text });
    }
    return Promise.resolve({});
  });
}

function audioEl() {
  return document.querySelector("audio") as HTMLAudioElement;
}

function lyricLines() {
  return Array.from(document.querySelectorAll<HTMLElement>(".lyric-line"));
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
  Object.defineProperty(HTMLMediaElement.prototype, "play", {
    configurable: true,
    writable: true,
    value: vi.fn().mockResolvedValue(undefined),
  });
  api.mediaUrl.mockImplementation((p: string) => p);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("TrackAudition 试听与歌词同步", () => {
  it("加载原文歌词、音量记忆、点行/键盘跳转、播放跟随与打点保存完整流程", async () => {
    localStorage.setItem("mld.auditionVolume", "0.6");
    const lyrics = deferred<unknown>();
    const raw = deferred<unknown>();
    api.get.mockImplementation((url: string) =>
      url.startsWith("/api/lyrics?") ? lyrics.promise : raw.promise,
    );
    api.post.mockResolvedValue({ ok: true });

    render(<TrackAudition trackId="t1" />);
    expect(api.get).toHaveBeenCalledWith("/api/lyrics?track=t1");
    expect(api.get).toHaveBeenCalledWith("/api/lrc/edit?track_id=t1");
    expect(api.mediaUrl).toHaveBeenCalledWith("/api/audio");
    expect(audioEl().getAttribute("src")).toBe("/api/audio?track=t1");
    expect(screen.getByText("正在读取歌词…")).toBeTruthy();
    expect(screen.getByText("暂无歌词")).toBeTruthy();
    expect(screen.getByText("60%")).toBeTruthy();
    const slider = screen.getByRole("slider", { name: "试听音量" }) as HTMLInputElement;
    expect(slider.value).toBe("0.6");

    // 原文无有效时间轴时回落到 /api/lyrics 的显示歌词。
    lyrics.resolve({ lines: [{ t: 2, text: "备用" }] });
    raw.resolve({ text: lrcText });
    expect(await screen.findByText("第一句")).toBeTruthy();
    expect(screen.getByText("第二句")).toBeTruthy();
    expect(screen.getByText("第三句")).toBeTruthy();
    expect(screen.queryByText("备用")).toBeNull();
    expect(screen.getByText("歌词 3 句")).toBeTruthy();
    expect(screen.getByText("点任一句可跳转；点「打点」把该句起点设成当前播放位置")).toBeTruthy();
    expect(screen.getByText("点播放，歌词会跟着走")).toBeTruthy();
    expect(screen.getAllByText(/共 3 句/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("0:01.50")).toBeTruthy();
    expect(screen.getByText("0:03.00")).toBeTruthy();
    expect(screen.getByText("0:05.25")).toBeTruthy();
    expect(audioEl().volume).toBeCloseTo(0.6, 5);

    // 点击歌词行与键盘操作都可以跳转并尝试播放。
    const lines = lyricLines();
    expect(lines).toHaveLength(3);
    fireEvent.click(lines[1]);
    expect(audioEl().currentTime).toBe(3);
    fireEvent.keyDown(lines[2], { key: "Enter" });
    expect(audioEl().currentTime).toBe(5.25);
    fireEvent.keyDown(lines[0], { key: " " });
    expect(audioEl().currentTime).toBe(1.5);
    expect(HTMLMediaElement.prototype.play).toHaveBeenCalledTimes(3);

    // 时间推进到第二句，当前行高亮与顶部信息更新。
    audioEl().currentTime = 3.1;
    fireEvent.timeUpdate(audioEl());
    expect(lyricLines()[1].className).toContain("on");
    expect(screen.getByText("第二句", { selector: ".audition-now-line" })).toBeTruthy();
    expect(screen.getByText(/0:03 \/ 0:05 · 共 3 句/)).toBeTruthy();

    // 元数据就绪时同步音量与当前句；时间回到开头会清空当前句。
    audioEl().currentTime = 1.6;
    fireEvent.loadedMetadata(audioEl());
    expect(audioEl().volume).toBeCloseTo(0.6, 5);
    expect(lyricLines()[0].className).toContain("on");
    audioEl().currentTime = 0;
    fireEvent.timeUpdate(audioEl());
    expect(screen.getByText("点播放，歌词会跟着走")).toBeTruthy();

    // 调整音量会立即写入 localStorage 并同步到音频元素。
    fireEvent.change(slider, { target: { value: "0.4" } });
    expect(localStorage.getItem("mld.auditionVolume")).toBe("0.4");
    expect(screen.getByText("40%")).toBeTruthy();
    expect(audioEl().volume).toBeCloseTo(0.4, 5);

    // 打点：把第二句改到 4.2 秒，后面的句子同步平移 Δ=1.2 秒。
    audioEl().currentTime = 4.2;
    fireEvent.click(screen.getAllByRole("button", { name: "打点" })[1]);
    expect(screen.getByText("0:04.20")).toBeTruthy();
    expect(screen.getByText("0:06.45")).toBeTruthy();
    expect(screen.getByText("时间轴有改动，点「保存打轴」写回同名 .lrc。")).toBeTruthy();
    const saveBtn = screen.getByRole("button", { name: "保存打轴" });
    const saved = deferred<unknown>();
    api.post.mockReturnValueOnce(saved.promise);
    fireEvent.click(saveBtn);
    await waitFor(() => expect(screen.getByRole("button", { name: "保存中…" })).toBeTruthy());
    saved.resolve({ ok: true });
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "时间轴已保存到 .lrc" }));
    expect(api.post).toHaveBeenCalledWith("/api/lrc/save", {
      id: "t1",
      text: "[ti:晨曲]\n[ar:歌手甲]\n[00:01.500]第一句\n[00:04.200]第二句\n[00:06.450]第三句",
      dry_run: false,
    });
    await waitFor(() => expect(screen.queryByRole("button", { name: "保存打轴" })).toBeNull());
    expect(screen.queryByText("时间轴有改动，点「保存打轴」写回同名 .lrc。")).toBeNull();
  });

  it("保存打轴失败提示错误并恢复可保存状态", async () => {
    mockRaw(lrcText);
    api.post.mockRejectedValueOnce(new Error("保存接口异常"));
    render(<TrackAudition trackId="t1" />);
    expect(await screen.findByText("第一句")).toBeTruthy();
    audioEl().currentTime = 2;
    fireEvent.click(screen.getAllByRole("button", { name: "打点" })[0]);
    fireEvent.click(screen.getByRole("button", { name: "保存打轴" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "保存接口异常" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "保存打轴" })).toBeTruthy());
    expect(screen.getByText("时间轴有改动，点「保存打轴」写回同名 .lrc。")).toBeTruthy();
  });

  it("只读访客不显示打点与保存入口，但仍可点歌词行跳转", async () => {
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    mockRaw(lrcText);
    render(<TrackAudition trackId="t1" />);
    expect(await screen.findByText("第一句")).toBeTruthy();
    expect(screen.getByText("只读访客：点任一句可跳转")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "打点" })).toBeNull();
    fireEvent.click(lyricLines()[2]);
    expect(audioEl().currentTime).toBe(5.25);
    expect(HTMLMediaElement.prototype.play).toHaveBeenCalledTimes(1);
  });

  it("原文解析不到时间轴时回落到显示歌词接口并处理 CRLF 换行", async () => {
    mockRaw("", { lines: [{ t: 1, text: "接口歌词\r" }, { t: "bad", text: "" }] });
    render(<TrackAudition trackId="t2" />);
    expect(await screen.findByText("接口歌词")).toBeTruthy();
    expect(screen.getByText("歌词 2 句")).toBeTruthy();
    expect(screen.getByText("0:01.00")).toBeTruthy();
    expect(screen.getAllByText("♪").length).toBeGreaterThanOrEqual(1);
  });

  it("两个接口都失败显示错误状态，接口空数据或无时间轴显示空歌词状态", async () => {
    api.get.mockRejectedValue(new Error("网络不可达"));
    const { unmount } = render(<TrackAudition trackId="t3" />);
    expect(await screen.findByText("歌词读取失败，可以点「编辑歌词」重建。")).toBeTruthy();
    expect(screen.getByText("暂无歌词")).toBeTruthy();
    // 没有歌词行时 timeupdate 不会报错。
    fireEvent.timeUpdate(audioEl());
    unmount();

    mockRaw("[ti:只有元信息]\n", { lines: [] });
    render(<TrackAudition trackId="t4" />);
    expect(await screen.findByText("这首歌没有 .lrc 歌词，点「智能匹配」或「编辑歌词」补一份。")).toBeTruthy();
    expect(screen.getByText("暂无歌词")).toBeTruthy();

    // 只有元信息的原文在没有显示歌词时也进入空状态。
    cleanup();
    mockRaw("[ti:只有元信息]\n", null);
    render(<TrackAudition trackId="t5" />);
    expect(await screen.findByText("这首歌没有 .lrc 歌词，点「智能匹配」或「编辑歌词」补一份。")).toBeTruthy();
  });

  it("多时间戳歌词行全部保留，保存时写回三位毫秒，保存中禁止继续打点", async () => {
    mockRaw("[00:01.5][00:03.250]副歌");
    const saved = deferred<unknown>();
    api.post.mockReturnValueOnce(saved.promise);
    render(<TrackAudition trackId="t9" />);
    expect(await screen.findAllByText("副歌")).toHaveLength(2);
    expect(screen.getByText("0:01.50")).toBeTruthy();
    expect(screen.getByText("0:03.25")).toBeTruthy();
    audioEl().currentTime = 4.321;
    fireEvent.click(screen.getAllByRole("button", { name: "打点" })[0]);
    fireEvent.click(screen.getByRole("button", { name: "保存打轴" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "保存中…" })).toBeTruthy());
    const stampBtn = screen.getAllByRole("button", { name: "打点" })[0] as HTMLButtonElement;
    expect(stampBtn.disabled).toBe(true);
    fireEvent.click(stampBtn);
    saved.resolve({ ok: true });
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "时间轴已保存到 .lrc" }));
    expect(api.post).toHaveBeenCalledWith("/api/lrc/save", {
      id: "t9",
      text: "[00:04.321]副歌\n[00:06.071]副歌",
      dry_run: false,
    });
  });

  it("切换曲目会重新拉取歌词并重置滚动位置", async () => {
    api.get.mockImplementation((url: string) => {
      if (url.startsWith("/api/lyrics?")) return Promise.resolve({ lines: [] });
      if (url.includes("track_id=first")) return Promise.resolve({ text: "[00:01.00]第一首" });
      return Promise.resolve({ text: "[00:02.00]第二首" });
    });
    const { rerender } = render(<TrackAudition trackId="first" />);
    expect(await screen.findByText("第一首")).toBeTruthy();
    const box = document.querySelector(".lyric-scroll") as HTMLElement;
    box.scrollTop = 80;
    rerender(<TrackAudition trackId="second" />);
    expect(await screen.findByText("第二首")).toBeTruthy();
    expect(document.querySelector(".lyric-scroll")).not.toBe(box);
    expect((document.querySelector(".lyric-scroll") as HTMLElement).scrollTop).toBe(0);
  });
});