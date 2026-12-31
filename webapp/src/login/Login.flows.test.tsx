// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { currentLang, t } from "../i18n";
import { useUi } from "../stores/ui";
import Login from "./Login";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

type Call = { url: string; init?: RequestInit };

/**
 * 统一 mock：/api/health 返回传入的体检结果；/api/login、/api/password、
 * /api/config/restore-corrupt 交给 handler 决定响应。其余请求 404。
 */
function mockLoginFetch(
  health: unknown | (() => Promise<Response>),
  handler: (url: string, init?: RequestInit) => Promise<Response> | Response = () =>
    jsonResponse(404, { error: "not found" }),
) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    calls.push({ url, init });
    if (url.endsWith("/api/health")) {
      if (typeof health === "function") return (health as () => Promise<Response>)();
      return jsonResponse(200, health);
    }
    return handler(url, init);
  });
  vi.stubGlobal("fetch", fetchMock);
  return { fetchMock, calls };
}

function lastBody(calls: Call[], suffix: string) {
  const hit = [...calls].reverse().find((c) => c.url.endsWith(suffix));
  return hit?.init?.body ? (JSON.parse(String(hit.init.body)) as Record<string, unknown>) : undefined;
}

beforeEach(() => {
  localStorage.clear();
  useUi.getState().setLang("zh-CN");
  useUi.setState({ toasts: [] });
});

afterEach(() => {
  cleanup();
  window.history.replaceState({}, "", "/");
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Login 启动体检分流", () => {
  it("体检接口异常时回落到普通登录，空密码阻止提交并提示", async () => {
    const { fetchMock } = mockLoginFetch(() => Promise.reject(new Error("health down")));
    render(<Login />);
    expect(await screen.findByRole("button", { name: "进入" })).toBeTruthy();
    expect(document.title).toContain("登录");
    expect(fetchMock).toHaveBeenCalledWith("/api/health", expect.objectContaining({ cache: "no-store" }));
    const pwd = screen.getByLabelText("密码") as HTMLInputElement;

    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(screen.getByText("请输入密码")).toBeTruthy();
    expect(document.activeElement).toBe(pwd);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("配置读取失败时锁定首次设置并展示重新检测", async () => {
    mockLoginFetch({ version: "2.3.21", config_read_failed: true });
    render(<Login />);
    expect(
      await screen.findByText("无法读取配置文件 config.json，首次设置与配置保存已停止。请检查应用数据目录的读取权限或磁盘状态后重启应用。"),
    ).toBeTruthy();
    expect(screen.getByRole("heading", { name: /配置读取失败/ })).toBeTruthy();
    expect(document.title).toContain("配置读取失败");
    expect(
      screen.getByText("配置文件 config.json 读取失败，已停止首次设置与配置保存。请检查应用数据目录的读取权限或磁盘状态，修复后重启应用。"),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "进入" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "重新检测" }));
    expect(screen.getByText("2.3.21", { exact: false })).toBeTruthy();
  });

  it("配置损坏：有备份且允许恢复时展示路径、确认恢复并提示成功", async () => {
    const { calls } = mockLoginFetch(
      {
        config_corrupt: true,
        config_backup: "config.json.bak",
        config_restore_allowed: true,
      },
      (url) => {
        if (url.endsWith("/api/config/restore-corrupt")) return jsonResponse(200, { ok: true });
        return jsonResponse(404, { error: "not found" });
      },
    );
    const realSetTimeout = window.setTimeout.bind(window);
    let reloadTimerMs = 0;
    const timeoutSpy = vi.spyOn(window, "setTimeout").mockImplementation(((
      fn: TimerHandler,
      ms?: number,
      ...args: unknown[]
    ) => {
      if (ms === 600) {
        reloadTimerMs = ms;
        return 0;
      }
      return realSetTimeout(fn, ms, ...args);
    }) as typeof setTimeout);
    render(<Login />);
    const restore = (await screen.findByRole("button", { name: "从备份恢复配置" })) as HTMLButtonElement;
    expect(screen.getByRole("heading", { name: /配置损坏/ })).toBeTruthy();
    expect(document.title).toContain("配置损坏");
    expect(screen.getByText(/配置文件 config.json 解析失败，已停止首次设置。/)).toBeTruthy();
    expect(screen.getByText(/可用恢复源：config\.json\.bak/)).toBeTruthy();
    expect(restore.disabled).toBe(false);

    fireEvent.click(restore);
    expect(await screen.findByText("配置已恢复，正在重新载入页面…")).toBeTruthy();
    expect(timeoutSpy).toHaveBeenCalledWith(expect.any(Function), 600);
    expect(reloadTimerMs).toBe(600);
    expect(lastBody(calls, "/api/config/restore-corrupt")).toBeUndefined();
  });

  it("配置损坏：无备份且当前入口不允许恢复时按钮禁用，不发送请求", async () => {
    const { fetchMock } = mockLoginFetch({
      config_corrupt: true,
      config_backup: "",
      config_restore_allowed: false,
    });
    render(<Login />);
    expect(await screen.findByText(/未找到可用备份，请手工修复数据目录中的 \.corrupt 文件。/)).toBeTruthy();
    expect(screen.getByText(/当前入口不允许恢复，请从飞牛桌面图标或 NAS 本机操作。/)).toBeTruthy();
    const restore = screen.getByRole("button", { name: "从备份恢复配置" }) as HTMLButtonElement;
    expect(restore.disabled).toBe(true);
    fireEvent.click(restore);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("配置损坏恢复失败时展示接口错误并恢复按钮", async () => {
    mockLoginFetch(
      { config_corrupt: true, config_backup: "", config_restore_allowed: true },
      (url) => {
        if (url.endsWith("/api/config/restore-corrupt")) return jsonResponse(500, { error: "备份不可写" });
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    const restore = (await screen.findByRole("button", { name: "从备份恢复配置" })) as HTMLButtonElement;
    fireEvent.click(restore);
    expect(await screen.findByText("备份不可写")).toBeTruthy();
    await waitFor(() => expect(restore.disabled).toBe(false));
  });
});

describe("Login 首次登录与改密流程", () => {
  it("首次登录展示初始密码并支持复制成功与降级选中", async () => {
    const writeText = vi.fn();
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    mockLoginFetch({
      must_change_password: true,
      initial_password: "init-pass-123",
      initial_password_file: "initial-password.txt",
    });
    render(<Login />);
    expect(await screen.findByText("初始密码（首次登录用）")).toBeTruthy();
    expect(screen.getByRole("heading", { name: /首次登录/ })).toBeTruthy();
    expect(document.title).toContain("首次登录");
    expect(screen.getByText("init-pass-123")).toBeTruthy();

    const btn = screen.getByRole("button", { name: "复制" });
    writeText.mockResolvedValueOnce(undefined);
    fireEvent.click(btn);
    await waitFor(() => expect(btn.textContent).toBe("已复制"));
    expect(writeText).toHaveBeenCalledWith("init-pass-123");

    writeText.mockRejectedValueOnce(new Error("blocked"));
    fireEvent.click(btn);
    await waitFor(() => expect(btn.textContent).toBe("请按 Ctrl+C"));
  });

  it("首次登录拿不到初始密码时展示密码文件位置", async () => {
    mockLoginFetch({
      must_change_password: true,
      initial_password: "",
      initial_password_file: "secret-init.txt",
    });
    render(<Login />);
    expect(await screen.findByText("secret-init.txt")).toBeTruthy();
    expect(screen.getByRole("heading", { name: /首次登录/ })).toBeTruthy();
    expect(screen.queryByText("初始密码（首次登录用）")).toBeNull();
    expect(screen.getByText(/初始密码保存在 NAS 应用数据目录的/)).toBeTruthy();
  });

  it("首次登录提交成功且带端口告警时保留告警并转入改密页", async () => {
    const { calls } = mockLoginFetch(
      { must_change_password: true, initial_password: "init-pass-123" },
      (url) => {
        if (url.endsWith("/api/login")) {
          return jsonResponse(200, {
            must_change_password: true,
            warning: "端口写入失败",
            warning_code: "setup_port_write_failed",
          });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    expect(await screen.findByRole("button", { name: "登录" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: /首次登录/ })).toBeTruthy();
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "init-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    expect(await screen.findByText("首次使用必须修改初始密码，改完才能进入主界面。")).toBeTruthy();
    expect(screen.getByText("凭据已保存，但监听端口写入失败，请检查数据目录可写性后手动配置端口")).toBeTruthy();
    expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("init-pass-123");
    expect(lastBody(calls, "/api/login")).toEqual({ username: "admin", password: "init-pass-123" });
    expect(document.title).toContain("修改初始密码");
  });

  it("URL 带 change=1 时首次登录直接进入改密页", async () => {
    window.history.replaceState({}, "", "/?change=1");
    mockLoginFetch({ must_change_password: true, initial_password: "init-pass-123" });
    render(<Login />);
    expect(await screen.findByText("首次使用必须修改初始密码，改完才能进入主界面。")).toBeTruthy();
    expect(screen.getByRole("heading", { name: /登录/ })).toBeTruthy();
    expect(document.title).toContain("修改初始密码");
    expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
  });

  it("改密页校验当前密码、长度、两次一致与新旧不同，并处理提交成功与失败", async () => {
    window.history.replaceState({}, "", "/?change=1");
    let fail = false;
    const { calls } = mockLoginFetch(
      { must_change_password: true, initial_password: "init-pass-123" },
      (url) => {
        if (url.endsWith("/api/password")) {
          if (fail) return jsonResponse(400, { error: "服务端拒绝" });
          return jsonResponse(200, { ok: true });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    await screen.findByText("首次使用必须修改初始密码，改完才能进入主界面。");
    const save = () => screen.getByRole("button", { name: /保存新密码并进入|保存中…/ }) as HTMLButtonElement;
    const oldPwd = screen.getByLabelText("当前密码") as HTMLInputElement;
    const newPwd = screen.getByLabelText("新密码（至少 8 位）") as HTMLInputElement;
    const newPwd2 = screen.getByLabelText("确认新密码") as HTMLInputElement;

    fireEvent.change(oldPwd, { target: { value: "" } });
    fireEvent.click(save());
    expect(screen.getByText("请输入当前密码")).toBeTruthy();

    fireEvent.change(oldPwd, { target: { value: "init-pass-123" } });
    fireEvent.change(newPwd, { target: { value: "short" } });
    fireEvent.click(save());
    expect(screen.getByText("新密码至少 8 位")).toBeTruthy();

    fireEvent.change(newPwd, { target: { value: "new-pass-123" } });
    fireEvent.change(newPwd2, { target: { value: "new-pass-124" } });
    fireEvent.click(save());
    expect(screen.getByText("两次输入的新密码不一致")).toBeTruthy();

    fireEvent.change(newPwd, { target: { value: "init-pass-123" } });
    fireEvent.change(newPwd2, { target: { value: "init-pass-123" } });
    fireEvent.click(save());
    expect(screen.getByText("新密码不能与初始密码相同")).toBeTruthy();
    expect(calls.filter((c) => c.url.endsWith("/api/password"))).toHaveLength(0);

    fail = true;
    fireEvent.change(newPwd, { target: { value: "new-pass-123" } });
    fireEvent.change(newPwd2, { target: { value: "new-pass-123" } });
    fireEvent.click(save());
    expect(await screen.findByText("服务端拒绝")).toBeTruthy();
    await waitFor(() => expect(save().disabled).toBe(false));
    expect(lastBody(calls, "/api/password")).toEqual({
      current_password: "init-pass-123",
      password: "new-pass-123",
    });

    fail = false;
    fireEvent.click(save());
    expect(await screen.findByText("初始密码已修改，正在进入主界面…")).toBeTruthy();
    expect(save().disabled).toBe(true);
    expect(save().textContent).toBe("保存中…");
  });
});

describe("Login 普通登录与首次设置", () => {
  it("普通登录空密码/接口错误/网络错误/成功提交流程", async () => {
    let mode: "http" | "network" | "ok" = "http";
    const { calls } = mockLoginFetch(
      { version: "2.3.21", token_enabled: true },
      (url) => {
        if (url.endsWith("/api/login")) {
          if (mode === "http") return jsonResponse(401, { error: "密码不正确" });
          if (mode === "network") return Promise.reject(new Error("network down"));
          return jsonResponse(200, { ok: true });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    expect(await screen.findByRole("button", { name: "进入" })).toBeTruthy();
    expect(screen.getByText("2.3.21", { exact: false })).toBeTruthy();
    const pwd = screen.getByLabelText("密码") as HTMLInputElement;
    fireEvent.change(screen.getByLabelText("账号"), { target: { value: "  admin  " } });
    fireEvent.change(pwd, { target: { value: "bad-pass" } });
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(await screen.findByText("密码不正确")).toBeTruthy();
    expect((screen.getByRole("button", { name: "进入" }) as HTMLButtonElement).disabled).toBe(false);

    mode = "network";
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(await screen.findByText(/network down/)).toBeTruthy();

    mode = "ok";
    fireEvent.change(pwd, { target: { value: "good-pass" } });
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    await waitFor(() => expect(calls.filter((c) => c.url.endsWith("/api/login"))).toHaveLength(3));
    expect(lastBody(calls, "/api/login")).toEqual({ username: "admin", password: "good-pass" });
  });

  it("登录返回未识别告警时展示原文并切换为进入主界面按钮", async () => {
    mockLoginFetch(
      { token_enabled: true },
      (url) => {
        if (url.endsWith("/api/login")) return jsonResponse(200, { warning: "  维护窗口请稍候  " });
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    await screen.findByRole("button", { name: "进入" });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "good-pass" } });
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(await screen.findByText("维护窗口请稍候")).toBeTruthy();
    const go = screen.getByRole("button", { name: "进入主界面" }) as HTMLButtonElement;
    expect(go.type).toBe("button");
    expect(go.disabled).toBe(false);
    fireEvent.click(go);
  });

  it("首次设置需要设置码：缺设置码拦截，填完提交目录数组、端口与设置码", async () => {
    const { calls } = mockLoginFetch(
      { first_setup: true, token_enabled: false, setup_code_required: true },
      (url) => {
        if (url.endsWith("/api/login")) {
          return jsonResponse(200, {
            must_change_password: true,
            warning: "端口已保存",
            warning_code: "setup_port_restart_required",
          });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    expect(await screen.findByLabelText("音乐库目录（每行一个绝对路径）")).toBeTruthy();
    expect(screen.getByRole("heading", { name: /首次设置/ })).toBeTruthy();
    expect(document.title).toContain("首次设置");
    expect(screen.getByText("首次使用：请输入设置码并设置管理员账号和密码。")).toBeTruthy();
    const setupCode = screen.getByLabelText("设置码") as HTMLInputElement;
    const pwd = screen.getByLabelText("密码") as HTMLInputElement;
    fireEvent.change(pwd, { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    expect(screen.getByText("请输入设置码：见应用数据目录下的 setup-code.txt")).toBeTruthy();
    expect(document.activeElement).toBe(setupCode);
    expect(calls.filter((c) => c.url.endsWith("/api/login"))).toHaveLength(0);

    fireEvent.change(setupCode, { target: { value: "  code-888  " } });
    fireEvent.change(screen.getByLabelText("音乐库目录（每行一个绝对路径）"), {
      target: { value: " /vol1/music \n\n /vol2/音乐 " },
    });
    fireEvent.change(screen.getByLabelText("局域网直连端口（留空用 8899）"), { target: { value: "9000" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    expect(await screen.findByText("凭据已保存，监听端口已保存，重启乐库医生后生效")).toBeTruthy();
    expect(lastBody(calls, "/api/login")).toEqual({
      username: "admin",
      password: "admin-pass-123",
      setup_code: "code-888",
      music_dirs: ["/vol1/music", "/vol2/音乐"],
      listen_port: 9000,
    });
    expect(await screen.findByText("首次使用必须修改初始密码，改完才能进入主界面。")).toBeTruthy();
  });

  it("首次设置同时显示端口告警和整池音乐根告警", async () => {
    const rootWarn = "音乐目录 /vol1 是 fnOS 存储池挂载根，扫描/整理可能覆盖整个存储池；建议改填其中的音乐子目录";
    mockLoginFetch(
      { first_setup: true, token_enabled: false, setup_code_required: false },
      (url) => {
        if (url.endsWith("/api/login")) {
          return jsonResponse(200, {
            must_change_password: true,
            warning: "端口已保存",
            warning_code: "setup_port_restart_required",
            warnings: [rootWarn],
          });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    await screen.findByLabelText("音乐库目录（每行一个绝对路径）");
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    expect(
      await screen.findByText(`凭据已保存，监听端口已保存，重启乐库医生后生效；${rootWarn}`),
    ).toBeTruthy();
  });

  it("首次设置免设置码：不显示设置码输入，非法端口和空目录不写入 payload", async () => {
    const { calls } = mockLoginFetch(
      { first_setup: true, token_enabled: false, setup_code_required: false },
      (url) => {
        if (url.endsWith("/api/login")) return jsonResponse(200, { ok: true });
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    expect(await screen.findByText("首次使用：请设置管理员账号和密码（飞牛网关管理员入口免设置码）。")).toBeTruthy();
    expect(screen.getByRole("heading", { name: /首次设置/ })).toBeTruthy();
    expect(screen.queryByLabelText("设置码")).toBeNull();
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.change(screen.getByLabelText("音乐库目录（每行一个绝对路径）"), { target: { value: "   \n  " } });
    const portInput = screen.getByLabelText("局域网直连端口（留空用 8899）") as HTMLInputElement;
    fireEvent.change(portInput, { target: { value: "70000" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    expect(portInput.validity.rangeOverflow).toBe(true);
    await act(async () => {
      await Promise.resolve();
    });
    expect(calls.filter((c) => c.url.endsWith("/api/login"))).toHaveLength(0);

    fireEvent.change(portInput, { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    await waitFor(() => expect(calls.filter((c) => c.url.endsWith("/api/login"))).toHaveLength(1));
    expect(lastBody(calls, "/api/login")).toEqual({ username: "admin", password: "admin-pass-123" });
  });

  it("首次设置提交成功后不带改密要求时不再显示登录表单", async () => {
    mockLoginFetch(
      { first_setup: true, token_enabled: false, setup_code_required: false },
      (url) => {
        if (url.endsWith("/api/login")) return jsonResponse(200, { ok: true });
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    await screen.findByLabelText("音乐库目录（每行一个绝对路径）");
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "完成设置并进入" }));
    await waitFor(() =>
      expect((screen.getByRole("button", { name: "完成设置并进入" }) as HTMLButtonElement).disabled).toBe(true),
    );
  });

  it("切换界面语言写入 store 并触发 reload", async () => {
    mockLoginFetch({ token_enabled: true });
    render(<Login />);
    await screen.findByRole("button", { name: "进入" });
    fireEvent.change(screen.getByLabelText("界面语言"), { target: { value: "en" } });
    expect(useUi.getState().lang).toBe("en");
    expect(currentLang()).toBe("en");
  });
});

describe("Login 响应校验", () => {
  const badResponse = (status: number) =>
    t("ui.api.service_returned_non_json_response", { status, path: "/api/login" });

  it("登录接口 200 返回 HTML 非 JSON 时按 bad_response 报错，不当作成功跳转", async () => {
    mockLoginFetch({ token_enabled: true }, (url) => {
      if (url.endsWith("/api/login")) {
        return new Response("<html>login</html>", {
          status: 200,
          headers: { "Content-Type": "text/html" },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    render(<Login />);
    await screen.findByRole("button", { name: "进入" });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "secret-pass" } });
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(await screen.findByText(badResponse(200))).toBeTruthy();
    const submit = screen.getByRole("button", { name: "进入" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(false);
  });

  it("登录接口 200 返回非对象 JSON 时同样按 bad_response 报错", async () => {
    mockLoginFetch({ token_enabled: true }, (url) => {
      if (url.endsWith("/api/login")) {
        return new Response("[]", {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    render(<Login />);
    await screen.findByRole("button", { name: "进入" });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "secret-pass" } });
    fireEvent.click(screen.getByRole("button", { name: "进入" }));
    expect(await screen.findByText(badResponse(200))).toBeTruthy();
    const submit = screen.getByRole("button", { name: "进入" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(false);
  });

  it("改密接口 200 返回 HTML 时显示错误并恢复按钮，不视为改密成功", async () => {
    window.history.replaceState({}, "", "/?change=1");
    mockLoginFetch(
      { must_change_password: true, initial_password: "init-pass-123" },
      (url) => {
        if (url.endsWith("/api/password")) {
          return new Response("<html>gateway</html>", {
            status: 200,
            headers: { "Content-Type": "text/html" },
          });
        }
        return jsonResponse(404, { error: "not found" });
      },
    );
    render(<Login />);
    await screen.findByText("首次使用必须修改初始密码，改完才能进入主界面。");
    fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "init-pass-123" } });
    fireEvent.change(screen.getByLabelText("新密码（至少 8 位）"), { target: { value: "new-pass-123" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "new-pass-123" } });
    const save = screen.getByRole("button", { name: "保存新密码并进入" }) as HTMLButtonElement;
    fireEvent.click(save);
    expect(
      await screen.findByText(
        t("ui.api.service_returned_non_json_response", { status: 200, path: "/api/password" }),
      ),
    ).toBeTruthy();
    await waitFor(() => expect((screen.getByRole("button", { name: "保存新密码并进入" }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.queryByText("初始密码已修改，正在进入主界面…")).toBeNull();
  });
});