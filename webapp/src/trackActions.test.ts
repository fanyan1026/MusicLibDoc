// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ post: vi.fn(), get: vi.fn() }));
vi.mock("./api/client", () => ({ post: api.post, get: api.get }));

import type { Track } from "./api/types";
import { useAuth } from "./stores/auth";
import { useLibrary } from "./stores/library";
import { useStatus } from "./stores/status";
import { useUi } from "./stores/ui";
import { flagBatch, trackMenuItems } from "./trackActions";

const libRefresh = vi.fn();
const statusRefresh = vi.fn();

function track(extra: Record<string, unknown> = {}) {
  return {
    id: "t1",
    album_id: "al1",
    tag_title: "晨曲",
    ...extra,
  } as unknown as Track;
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
  useLibrary.setState({ config: null, refresh: libRefresh as never });
  useStatus.setState({ refresh: statusRefresh as never });
  api.post.mockResolvedValue({ id: "job-1" });
});

afterEach(() => {
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
  useLibrary.setState({ config: null });
});

describe("trackMenuItems 菜单构建与权限门控", () => {
  it("只读或未知权限时只保留预览歌词与查看专辑入口", () => {
    const full = track({ lrc_lines: 1, inline_key: "k", perfect: true, instrumental: true, notbilingual: true });
    useAuth.setState({ role: "viewer", viewer: true, loaded: true });
    const items = trackMenuItems(full, { onPreviewLyric: () => undefined, onOpenAlbum: () => undefined });
    expect(items.map((x) => x.label)).toEqual(["预览歌词", "查看专辑"]);
    expect(items[0].hint).toContain("只读");
    expect(trackMenuItems(full)).toEqual([]);

    useAuth.setState({ role: "unknown", viewer: true, loaded: false });
    const noAlbum = track({ album_id: "" });
    const onlyPreview = trackMenuItems(noAlbum, { onPreviewLyric: () => undefined, onOpenAlbum: () => undefined });
    expect(onlyPreview.map((x) => x.label)).toEqual(["预览歌词"]);
  });

  it("管理员菜单随歌词/内嵌/标记状态切换文案与禁用项，并追加查看专辑", () => {
    const full = track({ lrc_lines: 2, inline_key: "APIC", perfect: true, instrumental: true, notbilingual: true });
    const items = trackMenuItems(full, { onPreviewLyric: () => undefined, onOpenAlbum: () => undefined });
    expect(items.map((x) => x.label)).toEqual([
      "预览歌词",
      "本地修复",
      "写内嵌歌词",
      "导出为 .lrc",
      "取消纯音乐标记",
      "取消已处理标记",
      "取消非双语标记",
      "重命名音频",
      "刮削标签",
      "查看专辑",
    ]);
    const write = items.find((x) => x.label === "写内嵌歌词")!;
    expect(write.disabled).toBe(false);
    expect(write.danger).toBe(true);
    expect(write.hint).toContain("把同名 .lrc 写进音频");
    const exportItem = items.find((x) => x.label === "导出为 .lrc")!;
    expect(exportItem.disabled).toBe(false);
    expect(exportItem.danger).toBe(true);
    expect(items.find((x) => x.label === "标为已处理")).toBeUndefined();

    const bare = track({ album_id: "" });
    const bareItems = trackMenuItems(bare);
    expect(bareItems.map((x) => x.label)).toEqual([
      "本地修复",
      "写内嵌歌词",
      "导出为 .lrc",
      "标为纯音乐",
      "标为已处理",
      "标为非双语",
      "重命名音频",
      "刮削标签",
    ]);
    expect(bareItems.find((x) => x.label === "写内嵌歌词")!.disabled).toBe(true);
    expect(bareItems.find((x) => x.label === "导出为 .lrc")!.disabled).toBe(true);
    expect(bareItems.find((x) => x.label === "标为已处理")!.disabled).toBe(true);
    expect(bareItems.find((x) => x.label === "标为非双语")!.disabled).toBe(true);
    expect(bareItems.find((x) => x.label === "标为纯音乐")!.disabled).toBeUndefined();
    expect(bareItems.find((x) => x.label === "写内嵌歌词")!.hint).toContain("没有同名 .lrc");
    expect(bareItems.find((x) => x.label === "导出为 .lrc")!.hint).toContain("没有内嵌歌词");
  });

  it("本地修复、刮削标签与重命名音频提交任务并处理失败提示", async () => {
    const t = track({ tag_title: "晨曲" });
    const items = trackMenuItems(t);
    items.find((x) => x.label === "本地修复")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/fix", { ids: ["t1"] }));
    expect(statusRefresh).toHaveBeenCalledTimes(1);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已提交单曲修复，进度见任务条" });

    api.post.mockClear();
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "刮削标签")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/auto", {
      ids: ["t1"],
      local_fix: false,
      download: false,
      tag_fix: true,
      album_match: true,
      instrumental: false,
      fill_meta: true,
    }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已提交单曲刮削" });

    api.post.mockClear();
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "重命名音频")!.onSelect();
    await vi.waitFor(() => expect(lastToast()?.text).toBe("请先在设置面板开启「允许重命名音频文件」"));
    expect(api.post).not.toHaveBeenCalled();

    useLibrary.setState({ config: { rename_audio_with_lrc: true } as never });
    useUi.setState({ toasts: [] });
    const untitled = trackMenuItems(track({ tag_title: "" }));
    untitled.find((x) => x.label === "重命名音频")!.onSelect();
    await vi.waitFor(() => expect(lastToast()?.text).toBe("这首没有音频标签标题，改名会得到空名字，先刮削标签"));
    expect(api.post).not.toHaveBeenCalled();

    const named = trackMenuItems(t);
    useUi.setState({ toasts: [] });
    named.find((x) => x.label === "重命名音频")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/fix", { ids: ["t1"], actions: ["rename_audio"] }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已提交重命名音频" });

    // 各动作请求异常都转成错误提示。
    api.post.mockRejectedValueOnce(new Error("修复接口失败"));
    useUi.setState({ toasts: [] });
    named.find((x) => x.label === "本地修复")!.onSelect();
    await vi.waitFor(() => expect(lastToast()?.text).toBe("修复失败：修复接口失败"));

    api.post.mockRejectedValueOnce(new Error("刮削接口失败"));
    useUi.setState({ toasts: [] });
    named.find((x) => x.label === "刮削标签")!.onSelect();
    await vi.waitFor(() => expect(lastToast()?.text).toBe("刮削失败：刮削接口失败"));

    api.post.mockRejectedValueOnce(new Error("重命名接口失败"));
    useUi.setState({ toasts: [] });
    named.find((x) => x.label === "重命名音频")!.onSelect();
    await vi.waitFor(() => expect(lastToast()?.text).toBe("重命名失败：重命名接口失败"));
  });
});

describe("内嵌歌词写入与导出", () => {
  it("写内嵌歌词校验同名 lrc、确认文案、拒绝取消与成功/失败请求", async () => {
    const noLrc = trackMenuItems(track());
    noLrc.find((x) => x.label === "写内嵌歌词")!.onSelect();
    await vi.waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "这首没有同名 .lrc，先下载或导入一份再写入内嵌" }));
    expect(api.post).not.toHaveBeenCalled();

    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    const plain = trackMenuItems(track({ lrc_name: "a.lrc" }));
    plain.find((x) => x.label === "写内嵌歌词")!.onSelect();
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(String(confirm.mock.calls[0][0])).toContain("音频目前没有内嵌歌词，本次会新写入一份。");
    expect(String(confirm.mock.calls[0][0])).toContain("a.lrc");
    expect(api.post).not.toHaveBeenCalled();

    confirm.mockReturnValue(true);
    useUi.setState({ toasts: [] });
    plain.find((x) => x.label === "写内嵌歌词")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/fix", {
      ids: ["t1"],
      actions: ["write_inline_lyrics"],
      force_actions: ["write_inline_lyrics"],
      force: true,
      overwrite: true,
    }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已提交：写入音频内嵌歌词" });

    api.post.mockClear();
    const inline = trackMenuItems(track({ lrc_path: "/music/a.lrc", inline_key: "APIC" }));
    useUi.setState({ toasts: [] });
    inline.find((x) => x.label === "写内嵌歌词")!.onSelect();
    expect(String(confirm.mock.calls[2][0])).toContain("音频里已有内嵌歌词，本次会替换它。");
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledTimes(1));

    api.post.mockRejectedValueOnce(new Error("磁盘只读"));
    useUi.setState({ toasts: [] });
    inline.find((x) => x.label === "写内嵌歌词")!.onSelect();
    await vi.waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "写入内嵌失败：磁盘只读" }));
  });

  it("导出 .lrc 校验内嵌歌词、覆盖确认、取消与成功/失败请求", async () => {
    const none = trackMenuItems(track());
    none.find((x) => x.label === "导出为 .lrc")!.onSelect();
    await vi.waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "这首音频里没有内嵌歌词，没有可导出的内容" }));
    expect(api.post).not.toHaveBeenCalled();

    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    const fresh = trackMenuItems(track({ inline_key: "APIC" }));
    fresh.find((x) => x.label === "导出为 .lrc")!.onSelect();
    expect(String(confirm.mock.calls[0][0])).toBe("当前没有同名 .lrc，会新建一份。");
    expect(api.post).not.toHaveBeenCalled();

    const existed = track({ inline_key: "APIC", lrc_lines: 3, lrc_name: "b.lrc" });
    const items = trackMenuItems(existed);
    items.find((x) => x.label === "导出为 .lrc")!.onSelect();
    expect(String(confirm.mock.calls[1][0])).toContain("同名 .lrc「b.lrc」已存在，继续会覆盖它");

    confirm.mockReturnValue(true);
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "导出为 .lrc")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/fix", {
      ids: ["t1"],
      actions: ["export_inline_lyrics"],
      overwrite: true,
    }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已提交：内嵌歌词导出" });

    api.post.mockRejectedValueOnce(new Error("导出接口失败"));
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "导出为 .lrc")!.onSelect();
    await vi.waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "导出失败：导出接口失败" }));
  });
});

describe("人工标记与批量标记", () => {
  it("单曲标记、取消标记、纯音乐与非双语标记分别提交并刷新曲库", async () => {
    const items = trackMenuItems(track({ lrc_lines: 1 }));
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "标为已处理")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/track/flag", { id: "t1", flag: "perfect", value: true }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已标记" });
    expect(libRefresh).toHaveBeenCalledTimes(1);

    api.post.mockClear();
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "标为纯音乐")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/track/flag", { id: "t1", flag: "instrumental", value: true }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已标记" });

    api.post.mockClear();
    useUi.setState({ toasts: [] });
    items.find((x) => x.label === "标为非双语")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/track/flag", { id: "t1", flag: "notbilingual", value: true }));

    const flagged = trackMenuItems(track({ lrc_lines: 1, perfect: true, instrumental: true, notbilingual: true }));
    expect(flagged.map((x) => x.label)).toEqual(expect.arrayContaining(["取消已处理标记", "取消纯音乐标记", "取消非双语标记"]));
    api.post.mockClear();
    useUi.setState({ toasts: [] });
    flagged.find((x) => x.label === "取消已处理标记")!.onSelect();
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/track/flag", { id: "t1", flag: "perfect", value: false }));
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已取消标记" });

    api.post.mockRejectedValueOnce(new Error("标记接口失败"));
    useUi.setState({ toasts: [] });
    flagged.find((x) => x.label === "取消纯音乐标记")!.onSelect();
    await vi.waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "标记失败：标记接口失败" }));
  });

  it("批量标记校验空选择、消息兜底与失败提示", async () => {
    await flagBatch([], "perfect", true);
    expect(lastToast()).toMatchObject({ kind: "warn", text: "先勾选曲目" });
    expect(api.post).not.toHaveBeenCalled();

    api.post.mockResolvedValueOnce({ message: "批量标记完成" });
    await flagBatch(["a", "b"], "perfect", true);
    expect(api.post).toHaveBeenCalledWith("/api/track/flag-batch", { ids: ["a", "b"], flag: "perfect", value: true });
    expect(lastToast()).toMatchObject({ kind: "ok", text: "批量标记完成" });

    api.post.mockResolvedValueOnce({});
    useUi.setState({ toasts: [] });
    await flagBatch(["a", "b"], "perfect", false);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已取消标记 2 首" });
    expect(libRefresh).toHaveBeenCalledTimes(2);

    api.post.mockResolvedValueOnce({ message: "" });
    useUi.setState({ toasts: [] });
    await flagBatch(["x"], "instrumental", true);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "已标记 1 首" });

    api.post.mockRejectedValueOnce(new Error("网络异常"));
    useUi.setState({ toasts: [] });
    await flagBatch(["a"], "notbilingual", true);
    expect(lastToast()).toMatchObject({ kind: "err", text: "批量标记失败：网络异常" });
  });
});