/**
 * 登录 / 首次设置 / 首次改密页（单入口 SPA 的登录路由：服务端把 /login.html 也指向 index.html，由 main.tsx 按路径渲染本组件）。
 *
 * 与主界面共用主题变量与 i18n（词典按中文源文案查表，所有文案显式走模块导出的 t()/trApi()）。
 */
import { useEffect, useRef, useState } from "react";
import { currentLang, t, trApi, trText, type MessageKey } from "../i18n";
import { useUi } from "../stores/ui";

type Health = {
  version?: string;
  config_corrupt?: boolean;
  config_read_failed?: boolean;
  config_backup?: string;
  config_restore_allowed?: boolean;
  must_change_password?: boolean;
  initial_password?: string;
  initial_password_file?: string;
  first_setup?: boolean;
  token_enabled?: boolean;
  setup_code_required?: boolean;
};

type Mode = "loading" | "corrupt" | "config-error" | "first-login" | "first-setup" | "login" | "change";

function lang(): "zh-CN" | "en" {
  return currentLang();
}

/** 反向代理下页面可能挂在 /app/xxx 或 /app/xxx/ 下面，接口路径跟着当前 URL 走。 */
const BASE = (() => {
  const p = location.pathname || "/";
  if (p.endsWith("/")) return p;
  if (!/\.(?:html?|css|js|mjs|json|txt|png|jpg|jpeg|webp|gif|svg|ico)$/i.test(p)) return p + "/";
  return p.replace(/[^/]*$/, "");
})();

/**
 * 登录响应里的 warning 是后端固定中文文案。能拿到 warning_code 时按 code 查词典，
 * 拿不到（旧后端/未知 code）再回退原文；warnings 是附加告警（如宽音乐根提示）。
 */
function localizedWarning(j: Record<string, unknown>): string {
  const parts: string[] = [];
  const raw = typeof j.warning === "string" ? j.warning.trim() : "";
  if (raw) {
    const code = typeof j.warning_code === "string" ? j.warning_code.trim() : "";
    if (code === "setup_port_write_failed") {
      parts.push(t("ui.login.credentials_saved_but_writing_listening"));
    } else if (code === "setup_port_restart_required") {
      parts.push(t("ui.login.credentials_saved_and_listen_port"));
    } else {
      parts.push(trText(raw));
    }
  }
  const extra = Array.isArray(j.warnings) ? j.warnings : [];
  for (const item of extra) {
    const text = typeof item === "string" ? item.trim() : "";
    if (text) parts.push(trText(text));
  }
  return parts.join("；");
}

class ApiFailure extends Error {
  api: Record<string, unknown>;
  constructor(api: Record<string, unknown>, fallback: string) {
    super(typeof api.error === "string" ? api.error : fallback);
    this.name = "ApiFailure";
    this.api = api;
  }
}

/** 登录页请求统一 45 秒超时：fetch 挂起时不能把提交按钮一直锁在忙状态。 */
const LOGIN_TIMEOUT_MS = 45000;

async function withLoginTimeout<T>(run: (signal: AbortSignal) => Promise<T>): Promise<T> {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), LOGIN_TIMEOUT_MS);
  try {
    return await run(ctrl.signal);
  } catch (e) {
    if (ctrl.signal.aborted) throw new Error(t("ui.common.request_timed_out"));
    throw e;
  } finally {
    clearTimeout(timer);
  }
}

function isJsonObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function badResponseFailure(path: string, status: number): ApiFailure {
  const displayPath = path.startsWith("/") ? path : `/${path}`;
  const msg = t("ui.api.service_returned_non_json_response", { status, path: displayPath });
  return new ApiFailure(
    { error: msg, code: "bad_response", params: { status, path: displayPath } },
    msg,
  );
}

async function postJson(path: string, body?: unknown): Promise<Record<string, unknown>> {
  return withLoginTimeout(async (signal) => {
    const r = await fetch(BASE + path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
    });
    const ct = r.headers.get("content-type") || "";
    const jsonish = ct.includes("application/json") || ct.includes("+json");
    if (r.ok && !jsonish) throw badResponseFailure(path, r.status);
    let parsed: unknown = {};
    try {
      parsed = await r.json();
    } catch {
      if (r.ok) throw badResponseFailure(path, r.status);
    }
    if (!isJsonObject(parsed)) {
      if (r.ok) throw badResponseFailure(path, r.status);
      parsed = {};
    }
    const j = parsed as Record<string, unknown>;
    if (!r.ok || (typeof j.error === "string" && j.error)) {
      throw new ApiFailure(j.error ? j : { error: `HTTP ${r.status}` }, `HTTP ${r.status}`);
    }
    return j;
  });
}

function apiError(e: unknown, fallbackKey: MessageKey): string {
  const api = e instanceof ApiFailure ? e.api : { error: e instanceof Error ? e.message : String(e) };
  return trApi(api) || t(fallbackKey);
}

export default function Login() {
  const [mode, setMode] = useState<Mode>("loading");
  const [version, setVersion] = useState("");

  // 首次登录（内置 admin + 初始密码）
  const [initialPwd, setInitialPwd] = useState("");
  const [initialFile, setInitialFile] = useState("initial-password.txt");
  const [initialShown, setInitialShown] = useState(false);
  const [copyLabel, setCopyLabel] = useState("");
  // 首次设置
  const [needSetupCode, setNeedSetupCode] = useState(true);
  const [setupCode, setSetupCode] = useState("");
  const [musicDir, setMusicDir] = useState("");
  const [listenPort, setListenPort] = useState("8899");
  // 配置损坏
  const [corruptMsg, setCorruptMsg] = useState("");
  const [restoreAllowed, setRestoreAllowed] = useState(false);
  const [restoreMsg, setRestoreMsg] = useState("");
  const [restoring, setRestoring] = useState(false);

  // 登录表单
  const [user, setUser] = useState("admin");
  const [pwd, setPwd] = useState("");
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  // 首设端口写入失败时后端回 warning：登录态已建立，先把告警展示给用户，确认后再进入主界面。
  const [warnGoto, setWarnGoto] = useState(false);

  // 改密表单
  const [oldPwd, setOldPwd] = useState("");
  const [newPwd, setNewPwd] = useState("");
  const [newPwd2, setNewPwd2] = useState("");
  const [changeMsg, setChangeMsg] = useState("");
  const [changeOk, setChangeOk] = useState(false);
  const [changing, setChanging] = useState(false);

  const pwdRef = useRef<HTMLInputElement>(null);
  const setupCodeRef = useRef<HTMLInputElement>(null);
  const oldPwdRef = useRef<HTMLInputElement>(null);
  const newPwdRef = useRef<HTMLInputElement>(null);
  const initialPwdRef = useRef<HTMLElement>(null);

  // 启动探测：/api/health 决定处于哪种模式
  useEffect(() => {
    let live = true;
    (async () => {
      try {
        const j = await withLoginTimeout(async (signal) => {
          const r = await fetch(BASE + "api/health", { cache: "no-store", signal });
          return (await r.json()) as Health;
        });
        if (!live) return;
        if (j.version) setVersion(String(j.version));
        if (j.config_read_failed) {
          // 读配置失败可能是权限/ACL/EIO，不能当作首次启动去引导重建管理员。
          setMode("config-error");
          return;
        }
        if (j.config_corrupt) {
          // 配置损坏后管理员凭据随默认配置一起“消失”，此时绝不能进入首设，
          // 否则会覆盖可恢复的配置。只展示损坏状态和受控恢复入口。
          setCorruptMsg(
            t("ui.login.failed_to_parse_config_json") +
              (j.config_backup
                ? t("ui.login.available_restore_source", { path: j.config_backup })
                : t("ui.login.no_usable_backup_found_repair")) +
              (j.config_restore_allowed ? "" : t("ui.login.restore_is_not_allowed_from")),
          );
          setRestoreAllowed(!!j.config_restore_allowed);
          setMode("corrupt");
          return;
        }
        if (j.must_change_password) {
          const shown = String(j.initial_password || "").trim();
          setInitialShown(!!shown);
          setInitialPwd(shown);
          if (j.initial_password_file) setInitialFile(String(j.initial_password_file));
          if (new URLSearchParams(location.search).get("change") === "1") {
            setMode("change");
          } else {
            setMode("first-login");
          }
          return;
        }
        if (j.first_setup || !j.token_enabled) {
          setNeedSetupCode(j.setup_code_required !== false);
          setMode("first-setup");
          return;
        }
        setMode("login");
      } catch {
        // 探不到就按普通登录处理
        if (live) setMode("login");
      }
    })();
    return () => {
      live = false;
    };
  }, []);

  // 标题 / 提示语随模式变化
  useEffect(() => {
    const title =
      mode === "corrupt"
        ? t("ui.login.musiclibdoc_config_corrupt")
        : mode === "config-error"
          ? t("ui.login.musiclibdoc_config_read_failed")
          : mode === "first-login"
          ? t("ui.login.musiclibdoc_first_sign_in")
          : mode === "first-setup"
            ? t("ui.login.musiclibdoc_first_setup")
            : mode === "change"
              ? t("ui.login.musiclibdoc_change_initial_password")
              : t("ui.login.musiclibdoc_sign_in");
    document.title = title;
    if (mode === "change") {
      // 预填的旧密码直接放进输入框时，聚焦新密码；否则聚焦当前密码。
      if (oldPwd) newPwdRef.current?.focus();
      else oldPwdRef.current?.focus();
    }
    // oldPwd 只在进入改密模式时用来判断预填，不作为触发依赖。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode]);

  const copyPwd = async () => {
    const v = initialPwd.trim();
    if (!v) return;
    try {
      await navigator.clipboard.writeText(v);
      setCopyLabel(t("ui.login.copied"));
      window.setTimeout(() => setCopyLabel(""), 1500);
    } catch {
      // 老浏览器/非安全上下文可能禁用 clipboard API，退化为选中文本。
      try {
        const el = initialPwdRef.current;
        if (el) {
          const r = document.createRange();
          r.selectNodeContents(el);
          const sel = window.getSelection();
          sel?.removeAllRanges();
          sel?.addRange(r);
        }
        setCopyLabel(t("ui.login.press_ctrl_c"));
      } catch {
        /* 忽略 */
      }
    }
  };

  const submitLogin = async (ev: React.FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    if (mode === "change" || mode === "loading" || mode === "corrupt" || busy) return;
    const u = user.trim();
    const p = pwd;
    if (!p) {
      setMsg(t("ui.login.enter_your_password"));
      pwdRef.current?.focus();
      return;
    }
    setBusy(true);
    setMsg("");
    try {
      const payload: Record<string, unknown> = { username: u, password: p };
      if (mode === "first-setup") {
        const code = setupCode.trim();
        if (needSetupCode && !code) {
          setMsg(t("ui.login.enter_setup_code_see_setup"));
          setupCodeRef.current?.focus();
          setBusy(false);
          return;
        }
        if (code) payload.setup_code = code;
        const dirs = musicDir.trim();
        if (dirs) {
          payload.music_dirs = dirs
            .split("\n")
            .map((s) => s.trim())
            .filter(Boolean);
        }
        const port = parseInt(listenPort, 10);
        if (port >= 1 && port <= 65535) payload.listen_port = port;
      }
      const j = await postJson("api/login", payload);
      const warnText = localizedWarning(j as Record<string, unknown>);
      if (j.must_change_password) {
        setPwd("");
        setOldPwd(p);
        setNewPwd("");
        setNewPwd2("");
        // 首设端口告警不能在进改密页时丢掉：带到改密提示里一并展示。
        setChangeMsg(warnText);
        setChangeOk(false);
        setMode("change");
        setBusy(false);
        return;
      }
      if (warnText) {
        // 凭据已保存、会话已签发：先停留展示端口告警，用户确认后再进入主界面。
        setMsg(warnText);
        setWarnGoto(true);
        setBusy(false);
        return;
      }
      location.replace(BASE);
    } catch (e) {
      setMsg(apiError(e, "ui.login.sign_in_failed"));
      setBusy(false);
      pwdRef.current?.select();
    }
  };

  const submitChange = async () => {
    const cur = oldPwd;
    const np = newPwd;
    const np2 = newPwd2;
    setChangeMsg("");
    setChangeOk(false);
    if (!cur) {
      setChangeMsg(t("ui.login.enter_your_current_password"));
      oldPwdRef.current?.focus();
      return;
    }
    if (np.length < 8) {
      setChangeMsg(t("ui.login.new_password_must_be_at"));
      newPwdRef.current?.focus();
      return;
    }
    if (np !== np2) {
      setChangeMsg(t("ui.login.new_passwords_do_not_match"));
      return;
    }
    if (np === cur) {
      setChangeMsg(t("ui.login.new_password_cannot_equal_initial"));
      newPwdRef.current?.focus();
      return;
    }
    setChanging(true);
    try {
      await postJson("api/password", { current_password: cur, password: np });
      setChangeMsg(t("ui.login.initial_password_changed_entering_main"));
      setChangeOk(true);
      location.replace(BASE);
    } catch (e) {
      setChangeMsg(apiError(e, "ui.login.change_failed"));
      setChanging(false);
    }
  };

  const restoreConfig = async () => {
    setRestoring(true);
    setRestoreMsg(t("ui.login.restoring"));
    try {
      await postJson("api/config/restore-corrupt");
      setRestoreMsg(t("ui.login.config_restored_reloading_page"));
      window.setTimeout(() => location.reload(), 600);
    } catch (e) {
      setRestoreMsg(apiError(e, "ui.login.restore_failed"));
      setRestoring(false);
    }
  };

  const onLangChange = (v: string) => {
    useUi.getState().setLang(v === "en" ? "en" : "zh-CN");
    location.reload();
  };

  const corrupt = mode === "corrupt";
  const configError = mode === "config-error";
  const firstSetup = mode === "first-setup";
  const firstLogin = mode === "first-login";
  const showLoginForm = mode !== "change" && mode !== "loading" && !configError;

  const modeTitle = corrupt
    ? t("ui.login.config_corrupt")
    : configError
      ? t("ui.login.config_read_failed")
      : firstLogin
        ? t("ui.login.first_sign_in")
        : firstSetup
          ? t("ui.login.first_setup")
          : t("ui.login.sign_in");
  const goLabel = corrupt
    ? t("ui.login.sign_in_locked")
    : firstSetup
      ? t("ui.login.complete_setup_and_enter")
      : firstLogin
        ? t("ui.login.sign_in")
        : t("ui.common.enter");
  const hint = corrupt
    ? t("ui.login.config_file_corrupt_first_time")
    : configError
      ? t("ui.login.unable_to_read_config_json")
      : firstLogin
        ? t("ui.login.enter_built_in_admin_account")
        : firstSetup
          ? needSetupCode
            ? t("ui.login.first_use_enter_setup_code")
            : t("ui.login.first_use_set_admin_account")
          : t("ui.login.enter_account_and_access_password");
  const goDisabled = mode === "loading" || corrupt || configError || busy || changing;

  return (
    <div className="login-shell">
      <form className="login-card" id="f" autoComplete="off" onSubmit={submitLogin}>
        <div className="login-top">
          <h1>
            {t("ui.common.musiclibdoc")} <span className="dot">·</span> {modeTitle}
          </h1>
          <select aria-label={t("ui.login.interface_language")} value={lang()} onChange={(e) => onLangChange(e.target.value)}>
            <option value="zh-CN">{t("ui.common.text")}</option>
            <option value="en">English</option>
          </select>
        </div>
        <p className="login-hint">{hint}</p>

        {configError ? (
          <div>
            <div className="login-warn">
              {t("ui.login.failed_to_read_config_json")}
            </div>
            <button
              type="button"
              className="login-btn secondary"
              onClick={() => location.reload()}
            >
              {t("ui.common.re_check")}
            </button>
          </div>
        ) : null}

        {corrupt ? (
          <div>
            <div className="login-warn">{corruptMsg}</div>
            <button
              type="button"
              className="login-btn secondary"
              disabled={restoring || !restoreAllowed}
              onClick={() => void restoreConfig()}
            >
              {t("ui.common.restore_config_from_backup")}
            </button>
            <div className={`login-msg${restoreMsg && !restoring ? "" : ""}`}>{restoreMsg}</div>
          </div>
        ) : null}

        {firstLogin ? (
          initialShown ? (
            <div>
              <label className="login-label" htmlFor="initialPwd">
                {t("ui.login.initial_password_for_first_sign")}
              </label>
              <div className="login-secret">
                <code id="initialPwd" ref={initialPwdRef}>
                  {initialPwd}
                </code>
                <button type="button" onClick={() => void copyPwd()}>
                  {copyLabel || t("ui.login.copy")}
                </button>
              </div>
              <div className="login-warn">
                {t("ui.login.not_needed_this_password_is")}
              </div>
            </div>
          ) : (
            <div className="login-extra">
              {t("ui.login.initial_password_is_stored_in")} <code>{initialFile}</code>
              {t("ui.login.mode_0600")}
              <br />
              {t("ui.login.when_opened_from_feiniu_desktop")}
            </div>
          )
        ) : null}

        {showLoginForm ? (
          <>
            {firstSetup && needSetupCode ? (
              <div>
                <label className="login-label" htmlFor="setupCode">
                  {t("ui.login.setup_code")}
                </label>
                <input
                  id="setupCode"
                  ref={setupCodeRef}
                  type="text"
                  placeholder={t("ui.login.see_setup_code_txt_in")}
                  autoComplete="off"
                  spellCheck={false}
                  value={setupCode}
                  onChange={(e) => setSetupCode(e.target.value)}
                />
                <div className="login-extra">
                  {t("ui.login.first_time_setup_requires_app")} <code>setup-code.txt</code>{" "}
                  {t(
                    "ui.login.for_one_time_setup_code",
                  )}
                </div>
              </div>
            ) : null}

            <label className="login-label" htmlFor="user">
              {t("ui.common.account")}
            </label>
            <input
              id="user"
              type="text"
              name="username"
              placeholder={t("ui.login.account_default_admin")}
              value={user}
              autoComplete="username"
              spellCheck={false}
              onChange={(e) => setUser(e.target.value)}
            />
            <label className="login-label" htmlFor="pwd">
              {t("ui.common.password")}
            </label>
            <input
              id="pwd"
              ref={pwdRef}
              type="password"
              placeholder={t("ui.common.password")}
              value={pwd}
              autoComplete="current-password"
              onChange={(e) => setPwd(e.target.value)}
            />

            {firstSetup ? (
              <div>
                <label className="login-label" htmlFor="musicDir">
                  {t("ui.login.music_library_directories_one_absolute")}
                </label>
                <textarea
                  id="musicDir"
                  rows={3}
                  placeholder="/vol1/1000/music"
                  value={musicDir}
                  onChange={(e) => setMusicDir(e.target.value)}
                />
                <label className="login-label" htmlFor="listenPort">
                  {t("ui.login.lan_direct_port_leave_blank")}
                </label>
                <input
                  id="listenPort"
                  type="number"
                  min={1}
                  max={65535}
                  placeholder="8899"
                  value={listenPort}
                  onChange={(e) => setListenPort(e.target.value)}
                />
                <div className="login-muted">
                  {t("ui.login.port_is_only_for_direct")}
                  <br />
                  {t("ui.login.music_directories_can_also_be")}
                </div>
                <details className="login-details">
                  <summary>{t("ui.login.feiniu_nas_playback_says_access")}</summary>
                  <div>
                    {t("ui.login.feiniu_apps_run_as_separate")} <code>musiclibdoc</code>{" "}
                    {t(
                      "ui.login.takes_effect_granting_directories_in",
                    )}{" "}
                    <code>700</code> / <code>600</code>
                    {t(
                      "ui.login.app_account_still_cannot_read",
                    )}
                    <pre>{t("ui.login.sudo_chmod_r_o_rx")}</pre>
                    {t(
                      "ui.login.after_running_restart_musiclibdoc_this",
                    )}{" "}
                    <code>sudo chmod o+x /vol2</code>
                    {t("ui.login.only_traverse_permission_not_directory")}
                  </div>
                </details>
              </div>
            ) : null}

            <button
              id="go"
              className="login-btn"
              type={warnGoto ? "button" : "submit"}
              disabled={goDisabled && !warnGoto}
              onClick={warnGoto ? () => location.replace(BASE) : undefined}
            >
              {warnGoto ? t("ui.login.enter_main_ui") : goLabel}
            </button>
            <div className="login-msg" id="msg">
              {msg}
            </div>

            {firstSetup ? (
              <div className="login-extra" id="setupHint">
                {t("ui.login.first_use_for_direct_access")}{" "}
                <code>setup-code.txt</code>{" "}
                {t(
                  "ui.login.to_get_setup_code_only",
                )}
              </div>
            ) : null}

            <details className="login-details">
              <summary>{t("ui.login.forgot_account_password")}</summary>
              <div>
                {t(
                  "ui.login.for_security_web_ui_offers",
                )}
                <div style={{ marginTop: 6 }}>
                  {t("ui.login.1_in_terminal_go_to")} <code>server/</code>
                  {t("ui.login.run")} <code>{t("ui.login.musiclibdoc_reset_auth_new_password")}</code>
                  {t("ui.login.to_restore_default_account_and")}
                </div>
                <div style={{ marginTop: 4 }}>
                  {t("ui.login.2_or_edit_app_data")} <code>config.json</code>
                  {t("ui.login.clear")} <code>access_token_hash</code>
                  {t("ui.login.and_restart_app")}
                </div>
                <div style={{ marginTop: 6 }}>
                  {t("ui.login.config_account_and_backups_are")}
                </div>
              </div>
            </details>
          </>
        ) : null}

        {mode === "change" ? (
          <div id="changeWrap">
            <p className="login-hint">{t("ui.login.first_use_requires_changing_initial")}</p>
            <label className="login-label" htmlFor="oldPwd">
              {t("ui.common.current_password")}
            </label>
            <input
              id="oldPwd"
              ref={oldPwdRef}
              type="password"
              autoComplete="current-password"
              placeholder={t("ui.login.initial_password_for_first_sign_2")}
              value={oldPwd}
              onChange={(e) => setOldPwd(e.target.value)}
            />
            <label className="login-label" htmlFor="newPwd">
              {t("ui.common.new_password_at_least_8")}
            </label>
            <input
              id="newPwd"
              ref={newPwdRef}
              type="password"
              autoComplete="new-password"
              placeholder={t("ui.login.new_password")}
              value={newPwd}
              onChange={(e) => setNewPwd(e.target.value)}
            />
            <label className="login-label" htmlFor="newPwd2">
              {t("ui.login.confirm_new_password")}
            </label>
            <input
              id="newPwd2"
              type="password"
              autoComplete="new-password"
              placeholder={t("ui.login.re_enter_new_password")}
              value={newPwd2}
              onChange={(e) => setNewPwd2(e.target.value)}
            />
            <button
              id="changeGo"
              className="login-btn"
              type="button"
              disabled={changing}
              onClick={() => void submitChange()}
            >
              {changing ? t("ui.common.saving") : t("ui.login.save_new_password_and_enter")}
            </button>
            <div className={`login-msg${changeOk ? " ok" : ""}`} id="changeMsg">
              {changeMsg}
            </div>
          </div>
        ) : null}

        {version ? (
          <div className="login-ver" id="ver">
            {t("ui.login.musiclibdoc_v_go_static_binary", { version })}
          </div>
        ) : null}
      </form>
    </div>
  );
}