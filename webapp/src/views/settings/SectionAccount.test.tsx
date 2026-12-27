// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ post: vi.fn(), get: vi.fn() }));
vi.mock("../../api/client", () => ({
  post: api.post,
  get: api.get,
  apiUrl: (p: string) => p,
}));

import type { Config } from "../../api/types";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { toDraft, type Draft } from "./model";
import { SectionAccount } from "./SectionAccount";

function deferred<T>() {
  let resolve: (v: T) => void = () => undefined;
  let reject: (e: Error) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function lastToast() {
  const list = useUi.getState().toasts;
  return list[list.length - 1];
}

const baseDraft = { ...toDraft({} as Config), login_username: "admin" } as Draft;

function renderAccount(overrides: Partial<Draft> = {}, opts: {
  cfg?: Config | null;
  saving?: boolean;
  viewer?: boolean;
  set?: ReturnType<typeof vi.fn>;
  save?: ReturnType<typeof vi.fn>;
} = {}) {
  const set = opts.set || vi.fn();
  const save = opts.save || vi.fn().mockResolvedValue(undefined);
  const draft = { ...baseDraft, ...overrides };
  const view = render(
    <SectionAccount
      draft={draft}
      set={set as never}
      save={save as never}
      saving={opts.saving ?? false}
      viewer={opts.viewer ?? false}
      cfg={opts.cfg === undefined ? ({ listen_port: 8899 } as Config) : opts.cfg}
    />,
  );
  return { ...view, set, save, draft };
}

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "admin", viewer: false, loaded: true });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  useUi.setState({ toasts: [] });
  useAuth.setState({ role: "unknown", viewer: true, loaded: false });
});

describe("SectionAccount 账号与通知", () => {
  it("展示只读用户名/监听端口、新端口生效提示与无配置保底", () => {
    renderAccount({}, { cfg: { listen_port: 8899, listen_port_restart_required: true, listen_port_saved: 9000 } as Config });
    expect(screen.getByText("账号与通知")).toBeTruthy();
    expect((screen.getByDisplayValue("admin") as HTMLInputElement).readOnly).toBe(true);
    expect((screen.getByDisplayValue("8899") as HTMLInputElement).readOnly).toBe(true);
    expect(screen.getByText("已保存新端口 9000，当前仍监听 8899，重启乐库医生后生效。")).toBeTruthy();
    cleanup();

    renderAccount({ notify_email: false, notify_wecom: false }, { cfg: null });
    expect(screen.getByDisplayValue("—")).toBeTruthy();
    expect(screen.queryByText(/已保存新端口/)).toBeNull();
    expect(screen.queryByText("SMTP 服务器")).toBeNull();
    expect(screen.queryByText("Webhook 地址")).toBeNull();
  });

  it("改密码校验按钮状态、请求去重、成功后重置登录态并跳登录页", async () => {
    const pending = deferred<unknown>();
    api.post.mockReturnValueOnce(pending.promise);
    renderAccount();
    const current = screen.getByPlaceholderText("当前密码");
    const next = screen.getByPlaceholderText("新密码（至少 8 位）");
    const btn = screen.getByRole("button", { name: "修改" }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    fireEvent.change(current, { target: { value: "old-pass" } });
    expect(btn.disabled).toBe(true);
    fireEvent.change(next, { target: { value: "new-pass-123" } });
    expect(btn.disabled).toBe(false);

    fireEvent.click(btn);
    fireEvent.click(btn);
    expect(api.post).toHaveBeenCalledTimes(1);
    expect(api.post).toHaveBeenCalledWith("/api/password", { password: "new-pass-123", current_password: "old-pass" });
    await waitFor(() => expect(btn.disabled).toBe(true));
    pending.resolve({ ok: true });
    await waitFor(() => expect(useAuth.getState().role).toBe("unknown"));
    expect(useAuth.getState().viewer).toBe(true);
    expect(useAuth.getState().loaded).toBe(false);
    expect(lastToast()).toMatchObject({ kind: "ok", text: "密码已修改，请重新登录" });
    expect((current as HTMLInputElement).value).toBe("");
    expect((next as HTMLInputElement).value).toBe("");
    expect(btn.disabled).toBe(true);
  });

  it("改密码失败提示原因并保留输入与按钮可用", async () => {
    api.post.mockRejectedValueOnce(new Error("当前密码错误"));
    renderAccount();
    fireEvent.change(screen.getByPlaceholderText("当前密码"), { target: { value: "bad" } });
    fireEvent.change(screen.getByPlaceholderText("新密码（至少 8 位）"), { target: { value: "new-pass-123" } });
    const btn = screen.getByRole("button", { name: "修改" }) as HTMLButtonElement;
    fireEvent.click(btn);
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "改密码失败：当前密码错误" }));
    expect((screen.getByPlaceholderText("当前密码") as HTMLInputElement).value).toBe("bad");
    expect(btn.disabled).toBe(false);
  });

  it("退出登录需确认，确认后调用退出接口且接口失败也继续清理跳转", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    api.post.mockResolvedValueOnce({});
    renderAccount();
    fireEvent.click(screen.getByRole("button", { name: "退出登录" }));
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(api.post).not.toHaveBeenCalled();

    confirm.mockReturnValue(true);
    fireEvent.click(screen.getByRole("button", { name: "退出登录" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/logout", {}));
    expect(confirm).toHaveBeenCalledTimes(2);

    api.post.mockClear();
    api.post.mockRejectedValueOnce(new Error("会话已失效"));
    api.post.mockResolvedValueOnce({});
    fireEvent.click(screen.getByRole("button", { name: "退出登录" }));
    await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/logout", {}));
  });

  it("发送测试通知展示接口消息、默认文案与失败原因，并防止重复点击", async () => {
    const pending = deferred<Record<string, unknown>>();
    api.post.mockReturnValueOnce(pending.promise);
    renderAccount();
    const btn = () => screen.getByRole("button", { name: "发送测试通知" }) as HTMLButtonElement;
    fireEvent.click(btn());
    expect(btn().disabled).toBe(true);
    expect(api.post).toHaveBeenCalledWith("/api/notify/test", {});
    pending.resolve({ message: "测试邮件已发出" });
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "测试邮件已发出" }));
    await waitFor(() => expect(btn().disabled).toBe(false));

    api.post.mockResolvedValueOnce({});
    fireEvent.click(btn());
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "ok", text: "测试通知已发送" }));

    api.post.mockRejectedValueOnce(new Error("SMTP 未配置"));
    fireEvent.click(btn());
    await waitFor(() => expect(lastToast()).toMatchObject({ kind: "err", text: "测试通知失败：SMTP 未配置" }));
    await waitFor(() => expect(btn().disabled).toBe(false));
  });

  it("邮件/企业微信开关与字段变更写入 sec-account 段，保存与只读门控生效", () => {
    const set = vi.fn();
    const save = vi.fn().mockResolvedValue(undefined);
    const { rerender } = renderAccount({}, { set, save });
    fireEvent.click(screen.getByRole("checkbox", { name: "启用 SMTP 邮件通知" }));
    expect(set).toHaveBeenLastCalledWith("notify_email", true, "sec-account");
    fireEvent.click(screen.getByRole("checkbox", { name: "启用企业微信机器人" }));
    expect(set).toHaveBeenLastCalledWith("notify_wecom", true, "sec-account");
    fireEvent.click(screen.getByRole("checkbox", { name: "下载歌词结束" }));
    expect(set).toHaveBeenLastCalledWith("on_download", false, "sec-account");
    fireEvent.click(screen.getByRole("button", { name: "保存账号与通知" }));
    expect(save).toHaveBeenCalledWith("sec-account");

    rerender(
      <SectionAccount
        draft={{
          ...baseDraft,
          notify_email: true,
          email_host: "smtp.old.com",
          email_port: 465,
          email_user: "u@old.com",
          email_pass: "",
          email_from: "u@old.com",
          email_to: "a@old.com,b@old.com",
          email_tls: true,
          notify_wecom: true,
          wecom_webhook: "",
          on_download: true,
          on_auto: true,
          on_error: true,
          on_ingest: false,
        }}
        set={set as never}
        save={save as never}
        saving={false}
        viewer={false}
        cfg={{ listen_port: 8899, notify: { wecom_webhook_set: true } } as Config}
      />,
    );
    expect(screen.getByDisplayValue("smtp.old.com")).toBeTruthy();
    expect(screen.getByDisplayValue("465")).toBeTruthy();
    expect(screen.getAllByDisplayValue("u@old.com").length).toBeGreaterThanOrEqual(2);
    expect(screen.getByPlaceholderText("已保存（留空沿用）")).toBeTruthy();
    expect(screen.getByDisplayValue("a@old.com,b@old.com")).toBeTruthy();
    fireEvent.change(screen.getByDisplayValue("smtp.old.com"), { target: { value: "smtp.new.com" } });
    expect(set).toHaveBeenLastCalledWith("email_host", "smtp.new.com", "sec-account");
    fireEvent.change(screen.getByDisplayValue("465"), { target: { value: "587" } });
    expect(set).toHaveBeenLastCalledWith("email_port", 587, "sec-account");
    fireEvent.change(screen.getByDisplayValue("a@old.com,b@old.com"), { target: { value: "c@new.com" } });
    expect(set).toHaveBeenLastCalledWith("email_to", "c@new.com", "sec-account");
    fireEvent.change(screen.getByPlaceholderText("已保存（留空沿用）"), { target: { value: "https://hook" } });
    expect(set).toHaveBeenLastCalledWith("wecom_webhook", "https://hook", "sec-account");
    fireEvent.click(screen.getByRole("checkbox", { name: "使用 TLS 加密连接" }));
    expect(set).toHaveBeenLastCalledWith("email_tls", false, "sec-account");
    fireEvent.click(screen.getByRole("checkbox", { name: "出现错误时" }));
    expect(set).toHaveBeenLastCalledWith("on_error", false, "sec-account");
    fireEvent.click(screen.getByRole("checkbox", { name: "有新文件入库" }));
    expect(set).toHaveBeenLastCalledWith("on_ingest", true, "sec-account");
  });

  it("保存中禁用保存按钮；只读访客隐藏修改、退出、保存与测试通知入口", () => {
    const save = vi.fn().mockResolvedValue(undefined);
    const { rerender } = renderAccount({}, { saving: true, save });
    expect((screen.getByRole("button", { name: "保存账号与通知" }) as HTMLButtonElement).disabled).toBe(true);

    rerender(
      <SectionAccount
        draft={baseDraft}
        set={vi.fn() as never}
        save={save as never}
        saving={false}
        viewer
        cfg={{ listen_port: 8899 } as Config}
      />,
    );
    expect(screen.queryByRole("button", { name: "修改" })).toBeNull();
    expect(screen.queryByRole("button", { name: "退出登录" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存账号与通知" })).toBeNull();
    expect(screen.queryByRole("button", { name: "发送测试通知" })).toBeNull();
    expect(screen.getByText("测试通知按当前已保存的配置发；改完字段要先保存再测。")).toBeTruthy();
  });
});