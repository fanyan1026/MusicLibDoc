/**
 * 登录 / 首次设置 / 首次改密页（单入口 SPA 的登录路由：服务端把 /login.html 也指向 index.html，由 main.tsx 按路径渲染本组件）。
 *
 * 与主界面共用主题变量与 i18n（词典按中文源文案查表，所有文案显式走模块导出的 t()/trApi()）。
 */
import { useEffect, useRef, useState } from "react";
import { currentLang, t, trApi } from "../i18n";
import { useUi } from "../stores/ui";
import { t as __t } from "../i18n";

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
 * 拿不到（旧后端/未知 code）再回退原文，保证英文界面不直接显示中文告警。
 */
function localizedWarning(j: Record<string, unknown>): string {
  const raw = typeof j.warning === "string" ? j.warning.trim() : "";
  if (!raw) return "";
  const code = typeof j.warning_code === "string" ? j.warning_code.trim() : "";
  if (code === "setup_port_write_failed") {
    return t("凭据已保存，但监听端口写入失败，请检查数据目录可写性后手动配置端口");
  }
  if (code === "setup_port_restart_required") {
    return t("凭据已保存，监听端口已保存，重启乐库医生后生效");
  }
  return t(raw);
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
    if (ctrl.signal.aborted) throw new Error(t("请求超时"));
    throw e;
  } finally {
    clearTimeout(timer);
  }
}

async function postJson(path: string, body?: unknown): Promise<Record<string, unknown>> {
  return withLoginTimeout(async (signal) => {
    const r = await fetch(BASE + path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
    });
    const j = (await r.json().catch(() => ({}))) as Record<string, unknown>;
    if (!r.ok) throw new ApiFailure(j.error ? j : { error: `HTTP ${r.status}` }, `HTTP ${r.status}`);
    return j;
  });
}

function apiError(e: unknown, fallbackKey: string): string {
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
            t("配置文件 config.json 解析失败，已停止首次设置。") +
              (j.config_backup
                ? t("可用恢复源：{path}", { path: j.config_backup })
                : t("未找到可用备份，请手工修复数据目录中的 .corrupt 文件。")) +
              (j.config_restore_allowed ? "" : t(" 当前入口不允许恢复，请从飞牛桌面图标或 NAS 本机操作。")),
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
        ? t("乐库医生 MusicLibDoc · 配置损坏")
        : mode === "config-error"
          ? t("乐库医生 MusicLibDoc · 配置读取失败")
          : mode === "first-login"
          ? t("乐库医生 MusicLibDoc · 首次登录")
          : mode === "first-setup"
            ? t("乐库医生 MusicLibDoc · 首次设置")
            : mode === "change"
              ? t("乐库医生 MusicLibDoc · 修改初始密码")
              : t("乐库医生 MusicLibDoc · 登录");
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
      setCopyLabel(t("已复制"));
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
        setCopyLabel(t("请按 Ctrl+C"));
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
      setMsg(t("请输入密码"));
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
          setMsg(t("请输入设置码：见应用数据目录下的 setup-code.txt"));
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
      setMsg(apiError(e, "登录失败"));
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
      setChangeMsg(t("请输入当前密码"));
      oldPwdRef.current?.focus();
      return;
    }
    if (np.length < 8) {
      setChangeMsg(t("新密码至少 8 位"));
      newPwdRef.current?.focus();
      return;
    }
    if (np !== np2) {
      setChangeMsg(t("两次输入的新密码不一致"));
      return;
    }
    if (np === cur) {
      setChangeMsg(t("新密码不能与初始密码相同"));
      newPwdRef.current?.focus();
      return;
    }
    setChanging(true);
    try {
      await postJson("api/password", { current_password: cur, password: np });
      setChangeMsg(t("初始密码已修改，正在进入主界面…"));
      setChangeOk(true);
      location.replace(BASE);
    } catch (e) {
      setChangeMsg(apiError(e, "修改失败"));
      setChanging(false);
    }
  };

  const restoreConfig = async () => {
    setRestoring(true);
    setRestoreMsg(t("正在恢复…"));
    try {
      await postJson("api/config/restore-corrupt");
      setRestoreMsg(t("配置已恢复，正在重新载入页面…"));
      window.setTimeout(() => location.reload(), 600);
    } catch (e) {
      setRestoreMsg(apiError(e, "恢复失败"));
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
    ? t("配置损坏")
    : configError
      ? t("配置读取失败")
      : firstLogin
        ? t("首次登录")
        : firstSetup
          ? t("首次设置")
          : t("登录");
  const goLabel = corrupt
    ? t("登录入口已锁定")
    : firstSetup
      ? t("完成设置并进入")
      : firstLogin
        ? t("登录")
        : t("进入");
  const hint = corrupt
    ? t("配置文件损坏，首次设置已停止。请先从备份恢复配置，避免账号和设置被覆盖。")
    : configError
      ? t("无法读取配置文件 config.json，首次设置与配置保存已停止。请检查应用数据目录的读取权限或磁盘状态后重启应用。")
      : firstLogin
        ? t("请输入内置账号 admin 和初始密码，登录成功后必须先修改密码才能使用。")
        : firstSetup
          ? needSetupCode
            ? t("首次使用：请输入设置码并设置管理员账号和密码。")
            : t("首次使用：请设置管理员账号和密码（飞牛网关管理员入口免设置码）。")
          : t("请输入账号和访问密码。");
  const goDisabled = mode === "loading" || corrupt || configError || busy || changing;

  return (
    <div className="login-shell">
      <form className="login-card" id="f" autoComplete="off" onSubmit={submitLogin}>
        <div className="login-top">
          <h1>
            {t("乐库医生")} <span className="dot">·</span> {__t(modeTitle)}
          </h1>
          <select aria-label={t("界面语言")} value={lang()} onChange={(e) => onLangChange(e.target.value)}>
            <option value="zh-CN">{__t("简体中文")}</option>
            <option value="en">English</option>
          </select>
        </div>
        <p className="login-hint">{__t(hint)}</p>

        {configError ? (
          <div>
            <div className="login-warn">
              {t("配置文件 config.json 读取失败，已停止首次设置与配置保存。请检查应用数据目录的读取权限或磁盘状态，修复后重启应用。")}
            </div>
            <button
              type="button"
              className="login-btn secondary"
              onClick={() => location.reload()}
            >
              {t("重新检测")}
            </button>
          </div>
        ) : null}

        {corrupt ? (
          <div>
            <div className="login-warn">{__t(corruptMsg)}</div>
            <button
              type="button"
              className="login-btn secondary"
              disabled={restoring || !restoreAllowed}
              onClick={() => void restoreConfig()}
            >
              {t("从备份恢复配置")}
            </button>
            <div className={`login-msg${restoreMsg && !restoring ? "" : ""}`}>{__t(restoreMsg)}</div>
          </div>
        ) : null}

        {firstLogin ? (
          initialShown ? (
            <div>
              <label className="login-label" htmlFor="initialPwd">
                {t("初始密码（首次登录用）")}
              </label>
              <div className="login-secret">
                <code id="initialPwd" ref={initialPwdRef}>
                  {initialPwd}
                </code>
                <button type="button" onClick={() => void copyPwd()}>
                  {copyLabel || __t("复制")}
                </button>
              </div>
              <div className="login-warn">
                {t("这个密码只用于首次登录，登录成功后必须立即修改；修改后本密码立即失效。")}
              </div>
            </div>
          ) : (
            <div className="login-extra">
              {t("初始密码保存在 NAS 应用数据目录的")} <code>{initialFile}</code>
              {t("（权限 0600）。")}
              <br />
              {t("从飞牛桌面图标或 NAS 本机打开时，可直接在本页看到初始密码。")}
            </div>
          )
        ) : null}

        {showLoginForm ? (
          <>
            {firstSetup && needSetupCode ? (
              <div>
                <label className="login-label" htmlFor="setupCode">
                  {t("设置码")}
                </label>
                <input
                  id="setupCode"
                  ref={setupCodeRef}
                  type="text"
                  placeholder={t("见应用数据目录 setup-code.txt")}
                  autoComplete="off"
                  spellCheck={false}
                  value={setupCode}
                  onChange={(e) => setSetupCode(e.target.value)}
                />
                <div className="login-extra">
                  {t("首次设置需要应用数据目录下")} <code>setup-code.txt</code>{" "}
                  {t(
                    "里的一次性设置码（权限 0600，仅 NAS 本机可读）；直连（含本机回环）都需输入，仅飞牛网关管理员入口免设置码。设置成功后该文件会自动删除。",
                  )}
                </div>
              </div>
            ) : null}

            <label className="login-label" htmlFor="user">
              {t("账号")}
            </label>
            <input
              id="user"
              type="text"
              name="username"
              placeholder={t("账号（默认 admin）")}
              value={user}
              autoComplete="username"
              spellCheck={false}
              onChange={(e) => setUser(e.target.value)}
            />
            <label className="login-label" htmlFor="pwd">
              {t("密码")}
            </label>
            <input
              id="pwd"
              ref={pwdRef}
              type="password"
              placeholder={t("密码")}
              value={pwd}
              autoComplete="current-password"
              onChange={(e) => setPwd(e.target.value)}
            />

            {firstSetup ? (
              <div>
                <label className="login-label" htmlFor="musicDir">
                  {t("音乐库目录（每行一个绝对路径）")}
                </label>
                <textarea
                  id="musicDir"
                  rows={3}
                  placeholder="/vol1/1000/music"
                  value={musicDir}
                  onChange={(e) => setMusicDir(e.target.value)}
                />
                <label className="login-label" htmlFor="listenPort">
                  {t("局域网直连端口（留空用 8899）")}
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
                  {t("端口只用于浏览器直连 http://NAS:端口；桌面图标走飞牛统一网关，不受影响。")}
                  <br />
                  {t("音乐目录也可以登录后再填（设置 → 乐库目录）。")}
                </div>
                <details className="login-details">
                  <summary>{t("飞牛 NAS 试听报「无权访问 / 文件不存在」？需要命令授权")}</summary>
                  <div>
                    {t("飞牛应用以独立账号")} <code>musiclibdoc</code>{" "}
                    {t(
                      "运行。仅在「设置 → 应用 → 乐库医生 → 访问权限」授权目录还不够：若文件本身权限是",
                    )}{" "}
                    <code>700</code> / <code>600</code>
                    {t(
                      "，应用账号仍读不到，试听会失败。请在 NAS 的 SSH 里执行（路径换成你的音乐目录，多个目录逐条执行）：",
                    )}
                    <pre>{__t("sudo chmod -R o+rX /vol2/1000/影视库2/音乐")}</pre>
                    {t(
                      "执行后重启乐库医生即可。这条命令只给「其他用户」加读权限，不改文件属主和属组。若仍失败，再执行",
                    )}{" "}
                    <code>sudo chmod o+x /vol2</code>
                    {t("（只给穿越、不给列目录）。")}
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
              {__t(warnGoto ? "进入主界面" : goLabel)}
            </button>
            <div className="login-msg" id="msg">
              {__t(msg)}
            </div>

            {firstSetup ? (
              <div className="login-extra" id="setupHint">
                {t("首次使用：直连（局域网或本机）请先查看应用数据目录下的")}{" "}
                <code>setup-code.txt</code>{" "}
                {t(
                  "取得设置码；仅飞牛网关管理员入口免设置码。音乐目录和端口可选填，也可以登录后再改。",
                )}
              </div>
            ) : null}

            <details className="login-details">
              <summary>{t("忘记账号 / 密码？")}</summary>
              <div>
                {t(
                  "出于安全考虑，网页端不提供「找回」——任何能打开这个页面的人都能重置，就等于没设密码。请在 NAS 上重置，二选一：",
                )}
                <div style={{ marginTop: 6 }}>
                  {t("① 终端进入应用安装目录的")} <code>server/</code>
                  {t("，执行")} <code>{__t("./MusicLibDoc --reset-auth 新密码")}</code>
                  {t("； 若要恢复默认账号和随机初始密码，把「新密码」留空后重启应用。")}
                </div>
                <div style={{ marginTop: 4 }}>
                  {t("② 或编辑应用数据目录的")} <code>config.json</code>
                  {t("，把")} <code>access_token_hash</code>
                  {t(" 清空后重启应用。")}
                </div>
                <div style={{ marginTop: 6 }}>
                  {t("配置、账号与备份都在应用数据目录，不在音乐库目录，重置不会动到你的歌曲和歌词。")}
                </div>
              </div>
            </details>
          </>
        ) : null}

        {mode === "change" ? (
          <div id="changeWrap">
            <p className="login-hint">{t("首次使用必须修改初始密码，改完才能进入主界面。")}</p>
            <label className="login-label" htmlFor="oldPwd">
              {t("当前密码")}
            </label>
            <input
              id="oldPwd"
              ref={oldPwdRef}
              type="password"
              autoComplete="current-password"
              placeholder={t("首次登录的初始密码")}
              value={oldPwd}
              onChange={(e) => setOldPwd(e.target.value)}
            />
            <label className="login-label" htmlFor="newPwd">
              {t("新密码（至少 8 位）")}
            </label>
            <input
              id="newPwd"
              ref={newPwdRef}
              type="password"
              autoComplete="new-password"
              placeholder={t("新密码")}
              value={newPwd}
              onChange={(e) => setNewPwd(e.target.value)}
            />
            <label className="login-label" htmlFor="newPwd2">
              {t("确认新密码")}
            </label>
            <input
              id="newPwd2"
              type="password"
              autoComplete="new-password"
              placeholder={t("再输一次新密码")}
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
              {__t(changing ? "保存中…" : "保存新密码并进入")}
            </button>
            <div className={`login-msg${changeOk ? " ok" : ""}`} id="changeMsg">
              {__t(changeMsg)}
            </div>
          </div>
        ) : null}

        {version ? (
          <div className="login-ver" id="ver">
            {t("乐库医生 MusicLibDoc v{version} · Go 静态二进制", { version })}
          </div>
        ) : null}
      </form>
    </div>
  );
}