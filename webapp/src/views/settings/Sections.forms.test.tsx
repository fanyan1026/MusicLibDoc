// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Config, OrganizeDetectedStyle, OrganizePreset } from "../../api/types";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { toDraft, type Draft, type SectionId } from "./model";
import { SectionAlias } from "./SectionAlias";
import { SectionAutomation } from "./SectionAutomation";
import { SectionNet } from "./SectionNet";
import { SectionOrganize } from "./SectionOrganize";

vi.mock("./NetPanels", () => ({
  SourcesProbePanel: () => <div data-testid="sources-probe" />,
  NetProbePanel: () => <div data-testid="net-probe" />,
  CookiePanel: () => <div data-testid="cookie-panel" />,
}));

vi.mock("./RegionsPanel", () => ({
  AliasSuggestPanel: ({ onApply }: { onApply: (lines: string[]) => void }) => (
    <button
      type="button"
      onClick={() => onApply(["  A = 甲  ", "B = 乙", "A = 甲"])}
    >
      stub-apply-alias
    </button>
  ),
  RegionsPanel: () => <div data-testid="regions-panel" />,
}));

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

function baseDraft(overrides: Partial<Draft> = {}): Draft {
  return { ...toDraft({} as Config), ...overrides };
}

type SetSpy = ReturnType<typeof vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>>;

function sectionProps(draft: Draft, overrides: {
  viewer?: boolean;
  saving?: boolean;
  set?: SetSpy;
  save?: ReturnType<typeof vi.fn>;
} = {}) {
  const set = overrides.set || vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
  const save = overrides.save || vi.fn(async () => undefined);
  return {
    draft,
    set,
    save,
    saving: overrides.saving ?? false,
    viewer: overrides.viewer ?? false,
  };
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("SectionNet 网络与 Cookie", () => {
  it("代理只写字段的输入、清除勾选、禁用联动、文本框写入与保存", () => {
    const set = vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
    const save = vi.fn(async () => undefined);
    const draft = baseDraft({
      proxy: "",
      proxy_set: true,
      proxy_clear: false,
      trusted_proxies: "10.0.0.0/8",
      gateway_admins: "admin",
      prefer_ipv4: false,
    });
    const { rerender } = render(<SectionNet {...sectionProps(draft, { set, save })} />);

    expect(screen.getByTestId("sources-probe")).toBeTruthy();
    expect(screen.getByTestId("net-probe")).toBeTruthy();
    expect(screen.getByTestId("cookie-panel")).toBeTruthy();
    const proxy = screen.getByLabelText(/^HTTP 代理/) as HTMLTextAreaElement;
    expect(proxy.value).toBe("");
    expect(proxy.placeholder).toBe("已保存（留空保留）");

    // 只输入空白不解除清除标记；输入非空值同时把 proxy_clear 置回 false。
    fireEvent.change(proxy, { target: { value: "   " } });
    expect(set).toHaveBeenLastCalledWith("proxy", "   ", "sec-net");
    fireEvent.change(proxy, { target: { value: "http://127.0.0.1:7890" } });
    expect(set).toHaveBeenLastCalledWith("proxy_clear", false, "sec-net");
    expect(set).toHaveBeenCalledWith("proxy", "http://127.0.0.1:7890", "sec-net");

    fireEvent.change(screen.getByLabelText(/^可信反向代理/), { target: { value: "10.0.0.0/8\n127.0.0.1" } });
    expect(set).toHaveBeenCalledWith("trusted_proxies", "10.0.0.0/8\n127.0.0.1", "sec-net");
    fireEvent.change(screen.getByLabelText(/^网关管理员名单/), { target: { value: "admin\nu2" } });
    expect(set).toHaveBeenCalledWith("gateway_admins", "admin\nu2", "sec-net");
    fireEvent.click(screen.getByLabelText("优先使用 IPv4（IPv6 不通时减少等待）"));
    expect(set).toHaveBeenCalledWith("prefer_ipv4", true, "sec-net");

    // 勾选清除：写入 proxy_clear=true 并同时清空 proxy 草稿。
    const clear = screen.getByLabelText("清除已保存的代理") as HTMLInputElement;
    expect(clear.checked).toBe(false);
    fireEvent.click(clear);
    expect(set).toHaveBeenCalledWith("proxy_clear", true, "sec-net");
    expect(set).toHaveBeenCalledWith("proxy", "", "sec-net");

    fireEvent.click(screen.getByRole("button", { name: "保存网络设置" }));
    expect(save).toHaveBeenCalledWith("sec-net");

    // proxy_clear=true 时代理输入禁用、placeholder 不显示；proxy_set=false 时没有清除勾选。
    rerender(
      <SectionNet
        {...sectionProps(baseDraft({ proxy: "", proxy_set: true, proxy_clear: true }), { saving: true })}
      />,
    );
    const disabledProxy = screen.getByLabelText(/^HTTP 代理/) as HTMLTextAreaElement;
    expect(disabledProxy.disabled).toBe(true);
    expect(disabledProxy.placeholder).toBe("");
    expect((screen.getByLabelText("清除已保存的代理") as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole("button", { name: "保存网络设置" }).hasAttribute("disabled")).toBe(true);

    rerender(<SectionNet {...sectionProps(baseDraft({ proxy_set: false }), { viewer: true })} />);
    expect(screen.queryByLabelText("清除已保存的代理")).toBeNull();
    expect(screen.queryByRole("button", { name: "保存网络设置" })).toBeNull();
  });
});

describe("SectionAlias 歌手与归类", () => {
  it("别名清单合并去重、复选框与保存以及只读隐藏", () => {
    const set = vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
    const save = vi.fn(async () => undefined);
    const draft = baseDraft({
      artist_alias_seed: true,
      artist_aliases: "Old = 旧名",
    });
    const { rerender } = render(<SectionAlias {...sectionProps(draft, { set, save })} />);
    expect(screen.getByTestId("regions-panel")).toBeTruthy();

    fireEvent.click(screen.getByLabelText("自动套用内置中英文别名清单"));
    expect(set).toHaveBeenCalledWith("artist_alias_seed", false, "sec-alias");

    fireEvent.change(screen.getByLabelText(/^手工别名清单/), { target: { value: "X = Y" } });
    expect(set).toHaveBeenCalledWith("artist_aliases", "X = Y", "sec-alias");

    fireEvent.click(screen.getByRole("button", { name: "stub-apply-alias" }));
    expect(set).toHaveBeenLastCalledWith("artist_aliases", "Old = 旧名\nA = 甲\nB = 乙", "sec-alias");

    fireEvent.click(screen.getByRole("button", { name: "保存别名" }));
    expect(save).toHaveBeenCalledWith("sec-alias");

    rerender(<SectionAlias {...sectionProps(draft, { viewer: true })} />);
    expect(screen.queryByRole("button", { name: "保存别名" })).toBeNull();
  });
});

describe("SectionAutomation 自动刮削", () => {
  it("自动刮削表单字段与立即检查状态、时间格式化、成功与失败", async () => {
    let autoState: Record<string, unknown> = { last_run: 1700000000, last_status: "" };
    let postResp: Record<string, unknown> = { message: "本轮已排队" };
    let failPost = false;
    let getCalls = 0;
    const set = vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
    const save = vi.fn(async () => undefined);
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method || "GET";
      if (url === "/api/auto-scrape" && method === "GET") {
        getCalls += 1;
        return jsonResponse(200, autoState);
      }
      if (url === "/api/auto-scrape" && method === "POST") {
        if (failPost) return jsonResponse(500, { error: "启动自动检查失败" });
        return jsonResponse(200, postResp);
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    const draft = baseDraft({
      auto_scrape: false,
      auto_scrape_batch: 20,
      watch: false,
      watch_debounce: 10,
    });
    const { rerender } = render(<SectionAutomation {...sectionProps(draft, { set, save })} />);
    expect(await screen.findByText(/上次 .+ · 未运行/)).toBeTruthy();

    fireEvent.click(screen.getByLabelText("定时自动处理新增与变更的曲目"));
    expect(set).toHaveBeenCalledWith("auto_scrape", true, "sec-auto");
    fireEvent.change(screen.getByLabelText(/^单批上限/), { target: { value: "50" } });
    expect(set).toHaveBeenCalledWith("auto_scrape_batch", 50, "sec-auto");
    fireEvent.change(screen.getByLabelText(/^目录监听防抖（秒）/), { target: { value: "15" } });
    expect(set).toHaveBeenCalledWith("watch_debounce", 15, "sec-auto");
    fireEvent.click(screen.getByLabelText("监听音乐库目录变化（远程挂载没有 inotify，需要手动「立即检查」）"));
    expect(set).toHaveBeenCalledWith("watch", true, "sec-auto");
    fireEvent.click(screen.getByRole("button", { name: "保存自动刮削" }));
    expect(save).toHaveBeenCalledWith("sec-auto");

    // 第一次立即检查：JSON 字符串时间戳、自定义成功消息。
    autoState = { last_run: 1700000000000, last_status: "running" };
    fireEvent.click(screen.getByRole("button", { name: "立即检查新增 / 变更" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "本轮已排队" }));
    expect(await screen.findByText(/上次 .+ · running/)).toBeTruthy();

    // 第二次：0 时间戳、默认成功消息。
    postResp = {};
    autoState = { last_run: 0, last_status: "done" };
    fireEvent.click(screen.getByRole("button", { name: "立即检查新增 / 变更" }));
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "已开始一轮自动检查" }));
    expect(await screen.findByText("上次 0 · done")).toBeTruthy();

    // 第三次：非数字时间戳回退原文；随后 POST 失败提示错误。
    autoState = { last_run: "not-a-number", last_status: "done" };
    fireEvent.click(screen.getByRole("button", { name: "立即检查新增 / 变更" }));
    expect(await screen.findByText("上次 not-a-number · done")).toBeTruthy();

    failPost = true;
    fireEvent.click(screen.getByRole("button", { name: "立即检查新增 / 变更" }));
    await waitFor(() => expect(lastToast()?.text).toContain("启动自动检查失败"));
    expect(getCalls).toBeGreaterThanOrEqual(4);

    useAuth.setState({ viewer: true });
    rerender(<SectionAutomation {...sectionProps(draft, { viewer: true, saving: true })} />);
    expect(screen.queryByRole("button", { name: "保存自动刮削" })).toBeNull();
    expect(screen.queryByRole("button", { name: "立即检查新增 / 变更" })).toBeNull();
  });

  it("状态读取失败提示错误并保持状态读取中", async () => {
    const set = vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/auto-scrape") return jsonResponse(500, { error: "自动状态读取失败" });
      return jsonResponse(404, {});
    }));
    render(<SectionAutomation {...sectionProps(baseDraft(), { set, saving: true })} />);
    expect(await screen.findByText("状态读取中…")).toBeTruthy();
    await waitFor(() => expect(lastToast()?.text).toContain("自动状态读取失败"));
    expect(screen.getByRole("button", { name: "保存自动刮削" }).hasAttribute("disabled")).toBe(true);
  });
});

describe("SectionOrganize 整理规则", () => {
  const presets: OrganizePreset[] = [
    { key: "std", name: "标准", template: "{artist}/{album}/{title}", note: "标准说明" },
    { key: "", name: "自定义方" },
  ];

  it("表单字段、风格下拉与套用模板、检测形状展示、保存与只读隐藏", () => {
    const set = vi.fn<(key: keyof Draft, value: unknown, section: SectionId) => void>();
    const save = vi.fn(async () => undefined);
    const applyPreset = vi.fn();
    const applyTemplate = vi.fn();
    const detected: OrganizeDetectedStyle = {
      template: "{artist}/{title}",
      note: "多数专辑按歌手/标题",
      matched: 8,
      total: 10,
    };
    const draft = baseDraft({
      inbox: "/inbox",
      root: "/music",
      template: "{artist}/{album}/{title}",
      overwrite: "quality",
      ffmpeg_path: "",
      reuse_album_dir: false,
      auto_ingest: false,
      auto_ingest_delay: 60,
      ledger_batch: 10,
      delete_source: false,
      verify_integrity: true,
    });
    const props = {
      ...sectionProps(draft, { set, save }),
      presets,
      matchedPreset: presets[0],
      detected,
      applyPreset,
      applyTemplate,
    };
    const { rerender } = render(<SectionOrganize {...props} />);

    expect(screen.getByText("标准说明")).toBeTruthy();
    expect(screen.getByText(/当前库形状：/)).toBeTruthy();
    expect(screen.getByText(/多数专辑按歌手\/标题/)).toBeTruthy();
    expect(screen.getByText(/（8\/10 /)).toBeTruthy();

    fireEvent.change(screen.getByLabelText(/^待整理目录新文件/), { target: { value: "/new-inbox" } });
    expect(set).toHaveBeenCalledWith("inbox", "/new-inbox", "sec-org");
    fireEvent.change(screen.getByLabelText(/^目标音乐库/), { target: { value: "/new-root" } });
    expect(set).toHaveBeenCalledWith("root", "/new-root", "sec-org");
    fireEvent.change(screen.getByLabelText(/^命名模板/), { target: { value: "{artist}/{title}" } });
    expect(set).toHaveBeenCalledWith("template", "{artist}/{title}", "sec-org");
    fireEvent.change(screen.getByLabelText(/^ffmpeg 路径/), { target: { value: "/usr/bin/ffmpeg" } });
    expect(set).toHaveBeenCalledWith("ffmpeg_path", "/usr/bin/ffmpeg", "sec-org");
    fireEvent.change(screen.getByLabelText(/^同名文件处理/), { target: { value: "never" } });
    expect(set).toHaveBeenCalledWith("overwrite", "never", "sec-org");
    fireEvent.change(screen.getByLabelText(/^自动整理延迟（秒）/), { target: { value: "120" } });
    expect(set).toHaveBeenCalledWith("auto_ingest_delay", 120, "sec-org");
    fireEvent.change(screen.getByLabelText(/^账本批量条数/), { target: { value: "50" } });
    expect(set).toHaveBeenCalledWith("ledger_batch", 50, "sec-org");

    fireEvent.click(screen.getByLabelText("复用已有专辑目录（不另建同名新目录）"));
    expect(set).toHaveBeenCalledWith("reuse_album_dir", true, "sec-org");
    fireEvent.click(screen.getByLabelText("待整理目录有变化时自动整理"));
    expect(set).toHaveBeenCalledWith("auto_ingest", true, "sec-org");
    fireEvent.click(screen.getByLabelText("整理成功后删除源文件（危险，默认关闭）"));
    expect(set).toHaveBeenCalledWith("delete_source", true, "sec-org");
    fireEvent.click(screen.getByLabelText("入库前后做完整性校验"));
    expect(set).toHaveBeenCalledWith("verify_integrity", false, "sec-org");

    const styleSelect = screen.getByLabelText(/^命名风格/) as HTMLSelectElement;
    expect(styleSelect.value).toBe("std");
    const options = Array.from(styleSelect.options).map((o) => o.textContent);
    expect(options).toEqual(["自定义（按当前模板）", "标准（std）", "自定义方"]);
    fireEvent.change(styleSelect, { target: { value: "" } });
    expect(applyPreset).toHaveBeenLastCalledWith(presets[1]);
    fireEvent.change(styleSelect, { target: { value: "std" } });
    expect(applyPreset).toHaveBeenLastCalledWith(presets[0]);

    fireEvent.click(screen.getByRole("button", { name: "套用到命名模板" }));
    expect(applyTemplate).toHaveBeenCalledWith("{artist}/{title}");
    fireEvent.click(screen.getByRole("button", { name: "保存整理规则" }));
    expect(save).toHaveBeenCalledWith("sec-org");

    // 无 matchedPreset/detected：提示回落到默认说明，不渲染检测形状区；只读隐藏套用与保存。
    rerender(
      <SectionOrganize
        {...sectionProps(draft, { viewer: true, saving: true })}
        presets={presets}
        applyPreset={applyPreset}
        applyTemplate={applyTemplate}
      />,
    );
    expect(screen.getByText("选择内置风格会把模板填进「命名模板」；没有选择时只用当前模板。")).toBeTruthy();
    expect(screen.queryByText(/当前库形状：/)).toBeNull();
    expect(screen.queryByRole("button", { name: "套用到命名模板" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存整理规则" })).toBeNull();

    // detected 缺省字段时展示兜底文案 0/0。
    rerender(
      <SectionOrganize
        {...sectionProps(draft)}
        presets={[]}
        detected={{ template: "t" }}
        applyPreset={applyPreset}
        applyTemplate={applyTemplate}
      />,
    );
    expect(screen.getByText(/命中多数派路径/)).toBeTruthy();
    expect(screen.getByText(/（0\/0 /)).toBeTruthy();
    fireEvent.change(screen.getByLabelText(/^命名风格/), { target: { value: "" } });
    expect(applyPreset).toHaveBeenLastCalledWith(undefined);
    fireEvent.click(screen.getByRole("button", { name: "套用到命名模板" }));
    expect(applyTemplate).toHaveBeenLastCalledWith("t");
  });
});