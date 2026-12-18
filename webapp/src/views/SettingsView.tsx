/**
 * 设置面板：所有配置一页收拢，改动按段保存。
 *
 * 每次保存只发改动的那几段（服务端按 patch 合并），避免把 cookies 等
 * 前端不该碰的字段用旧值覆盖回去；保存成功会重新拉一次配置确认真实值。
 *
 * 2.3.21 起把旧 UI 里散落的入口一次性补齐：目录自检、缓存/封面清理、日志、
 * CSV 报告、扫描诊断清单、目录统计、更新检查、配置恢复、接口体检、网络诊断、
 * Cookie 检测与清除、歌手地区分配表、别名建议、自动刮削与目录监听。
 * 动作型入口在 views/settings/ 下的面板里，这里只管配置表单与分段保存。
 */
import { useEffect, useMemo, useState } from "react";
import { get, post } from "../api/client";
import { Field } from "../components";
import { useLibrary } from "../stores/library";
import { useAuth } from "../stores/auth";
import { ACCENT_PRESETS, useUi } from "../stores/ui";
import type { Config, OrganizePreset, OrganizeStyleInfo } from "../api/types";
import { CachePanel, CoverDiagPanel, DirProbePanel, LogsPanel, RestorePanel, ScanSkippedPanel, TopDirsPanel, UpdatePanel } from "./settings/Panels";
import { CookiePanel, NetProbePanel, SourcesProbePanel } from "./settings/NetPanels";
import { AliasSuggestPanel, RegionsPanel } from "./settings/RegionsPanel";
import { t } from "../i18n";
import { t as __t } from "../i18n";

type Draft = {
  music_dirs: string;
  exclude_dirs: string;
  skip_hidden: boolean;
  scan_workers: number;
  min_match_score: number;
  tag_write: boolean;
  rename_audio_with_lrc: boolean;
  write_instrumental_lrc: boolean;
  verify_skip_instrumental: boolean;
  providers: Record<string, boolean>;
  existing_compare: string;
  lrclib_contact: string;
  lrclib_app_id: string;
  inbox: string;
  root: string;
  template: string;
  style: string;
  overwrite: string;
  auto_ingest: boolean;
  auto_ingest_delay: number;
  reuse_album_dir: boolean;
  delete_source: boolean;
  verify_integrity: boolean;
  ffmpeg_path: string;
  artist_alias_seed: boolean;
  artist_aliases: string;
  proxy: string;
  proxy_set: boolean;
  proxy_clear: boolean;
  prefer_ipv4: boolean;
  trusted_proxies: string;
  gateway_admins: string;
  login_username: string;
  notify_email: boolean;
  email_host: string;
  email_port: number;
  email_tls: boolean;
  email_user: string;
  email_pass: string;
  email_from: string;
  email_to: string;
  notify_wecom: boolean;
  wecom_webhook: string;
  on_download: boolean;
  on_auto: boolean;
  on_error: boolean;
  on_ingest: boolean;
  auto_scrape: boolean;
  auto_scrape_batch: number;
  watch: boolean;
  watch_debounce: number;
};

function toDraft(cfg: Config): Draft {
  const org = cfg.organize || {};
  const notify = cfg.notify || {};
  const net = (cfg.net || {}) as Record<string, unknown>;
  const auto = (cfg.auto_scrape || {}) as Record<string, unknown>;
  const watch = (cfg.watch || {}) as Record<string, unknown>;
  const lrclib = (cfg.lrclib || {}) as Record<string, unknown>;
  return {
    music_dirs: (cfg.music_dirs || []).join("\n"),
    exclude_dirs: (cfg.exclude_dirs || []).join("\n"),
    skip_hidden: !!cfg.skip_hidden,
    scan_workers: cfg.scan_workers ?? 4,
    min_match_score: cfg.min_match_score ?? 60,
    tag_write: cfg.tag_write !== false,
    rename_audio_with_lrc: !!cfg.rename_audio_with_lrc,
    write_instrumental_lrc: !!cfg.write_instrumental_lrc,
    verify_skip_instrumental: cfg.verify_skip_instrumental !== false,
    providers: {
      kugou: !!cfg.providers?.kugou,
      kuwo: !!cfg.providers?.kuwo,
      qq: !!cfg.providers?.qq,
      netease: !!cfg.providers?.netease,
      lrclib: !!cfg.providers?.lrclib,
    },
    existing_compare: String(cfg.existing_compare || "auto"),
    lrclib_contact: String(lrclib.contact || ""),
    lrclib_app_id: String(lrclib.app_id || "MusicLibDoc"),
    inbox: org.inbox || "",
    root: org.root || "",
    template: org.template || "",
    style: org.style || "",
    // overwrite 是三态字符串（quality / never / always），旧代码当布尔用，
    // 保存后会被服务端判成非法值静默丢弃，这里按真实类型读。
    overwrite: String(org.overwrite || "quality"),
    auto_ingest: !!org.auto_ingest,
    auto_ingest_delay: org.auto_ingest_delay ?? 120,
    reuse_album_dir: org.reuse_album_dir !== false,
    delete_source: !!org.delete_source,
    verify_integrity: org.verify_integrity !== false,
    ffmpeg_path: org.ffmpeg_path || "",
    artist_alias_seed: cfg.artist_alias_seed !== false,
    artist_aliases: (cfg.artist_aliases || []).join("\n"),
    proxy: "",
    proxy_set: !!net.proxy_set,
    proxy_clear: false,
    prefer_ipv4: net.prefer_ipv4 !== false,
    trusted_proxies: ((cfg.trusted_proxies as string[]) || []).join("\n"),
    gateway_admins: ((cfg.gateway_admins as string[]) || []).join("\n"),
    login_username: cfg.username || "",
    notify_email: !!notify.email_enabled,
    email_host: String(notify.email_host || ""),
    email_port: Number(notify.email_port) || 465,
    email_tls: notify.email_tls !== false,
    email_user: String(notify.email_user || ""),
    email_pass: "",
    email_from: String(notify.email_from || ""),
    email_to: String(notify.email_to || ""),
    notify_wecom: !!notify.wecom_enabled,
    wecom_webhook: "",
    on_download: !!notify.on_download,
    on_auto: !!notify.on_auto,
    on_error: !!notify.on_error,
    on_ingest: !!notify.on_ingest,
    auto_scrape: auto.enabled !== false,
    auto_scrape_batch: Number(auto.max_batch) || 200,
    watch: !!watch.enabled,
    watch_debounce: Number(watch.debounce_seconds) || 30,
  };
}

/** 每段保存时读取的草稿字段：保存某一段后，其它仍有未保存改动的段要按原样保留。 */
const SECTION_FIELDS: Record<string, (keyof Draft)[]> = {
  "sec-lib": ["music_dirs", "exclude_dirs", "skip_hidden"],
  "sec-scan": [
    "scan_workers", "min_match_score", "tag_write", "rename_audio_with_lrc", "write_instrumental_lrc",
    "verify_skip_instrumental", "providers",
  ],
  "sec-org": [
    "inbox", "root", "template", "style", "overwrite", "auto_ingest", "auto_ingest_delay",
    "reuse_album_dir", "delete_source", "verify_integrity", "ffmpeg_path",
  ],
  "sec-lyric": ["providers", "existing_compare", "lrclib_contact", "lrclib_app_id"],
  "sec-alias": ["artist_alias_seed", "artist_aliases"],
  "sec-net": ["proxy", "proxy_set", "proxy_clear", "prefer_ipv4", "trusted_proxies", "gateway_admins"],
  "sec-account": [
    "notify_email", "email_host", "email_port", "email_tls", "email_user", "email_pass", "email_from",
    "email_to", "notify_wecom", "wecom_webhook", "on_download", "on_auto", "on_error", "on_ingest",
  ],
  "sec-auto": ["auto_scrape", "auto_scrape_batch", "watch", "watch_debounce"],
};

/** 把服务器返回的新配置转成草稿，再叠回其它未保存段的本地改动。 */
function mergeDirtyDraft(base: Draft, cur: Draft, dirty: Set<string>): Draft {
  const out = { ...base };
  const rec = out as unknown as Record<string, unknown>;
  dirty.forEach((sec) => {
    (SECTION_FIELDS[sec] || []).forEach((k) => {
      rec[k] = cur[k];
    });
  });
  return out;
}

const SECTIONS = [
  { id: "sec-skin", label: "皮肤与外观" },
  { id: "sec-lib", label: "音乐库" },
  { id: "sec-scan", label: "扫描与标签" },
  { id: "sec-org", label: "整理规则" },
  { id: "sec-lyric", label: "歌词与来源" },
  { id: "sec-alias", label: "歌手与归类" },
  { id: "sec-net", label: "网络与 Cookie" },
  { id: "sec-account", label: "账号与通知" },
  { id: "sec-auto", label: "自动刮削" },
  { id: "sec-maint", label: "维护与关于" },
];

/** 通知测试结果可能带 message；统一取一个能看懂的字符串。 */
const asText = (v: unknown) => (v == null ? "" : String(v));

export default function SettingsView() {
  // 只读访客：不展示任何保存/改密/退出/触发维护任务的入口，后端仍兜底拦截。
  const viewer = useAuth((s) => s.viewer);
  const cfg = useLibrary((s) => s.config);
  const [version, setVersion] = useState("");
  const [draft, setDraft] = useState<Draft | null>(cfg ? toDraft(cfg) : null);
  const [dirty, setDirty] = useState<Set<string>>(new Set());
  const [saving, setSaving] = useState(false);
  const [currentPass, setCurrentPass] = useState("");
  const [password, setPassword] = useState("");
  const [notifyBusy, setNotifyBusy] = useState(false);
  const [styleInfo, setStyleInfo] = useState<OrganizeStyleInfo | null>(null);
  const skinTheme = useUi((s) => s.theme);
  const setSkinTheme = useUi((s) => s.setTheme);
  const accent = useUi((s) => s.accent);
  const opacity = useUi((s) => s.opacity);
  const setAccent = useUi((s) => s.setAccent);
  const setOpacity = useUi((s) => s.setOpacity);
  const resetSkin = useUi((s) => s.resetSkin);

  useEffect(() => {
    if (cfg && !draft) setDraft(toDraft(cfg));
  }, [cfg, draft]);

  // 版本号只从 /api/health 取：状态轮询不含版本，别为一行字去改轮询结构。
  useEffect(() => {
    void get<Record<string, unknown>>("/api/health")
      .then((h) => setVersion(String(h.version || "")))
      .catch(() => undefined);
  }, []);

  // 内置命名风格与「当前库形状」：选择风格只填模板，整理执行仍以模板为准。
  useEffect(() => {
    void get<OrganizeStyleInfo>("/api/organize/style")
      .then(setStyleInfo)
      .catch(() => undefined);
  }, []);

  const set = <K extends keyof Draft>(key: K, value: Draft[K], section: string) => {
    setDraft((d) => (d ? { ...d, [key]: value } : d));
    setDirty((s) => new Set(s).add(section));
  };

  const save = async (section?: string) => {
    if (!draft) return;
    setSaving(true);
    const patch: Record<string, unknown> = {};
    const org: Record<string, unknown> = {};
    const notify: Record<string, unknown> = {};
    const net: Record<string, unknown> = {};
    const auto: Record<string, unknown> = {};
    const watch: Record<string, unknown> = {};
    if (!section || section === "sec-lib") {
      patch.music_dirs = draft.music_dirs.split("\n").map((s) => s.trim()).filter(Boolean);
      patch.exclude_dirs = draft.exclude_dirs.split("\n").map((s) => s.trim()).filter(Boolean);
      patch.skip_hidden = draft.skip_hidden;
    }
    if (!section || section === "sec-scan") {
      patch.scan_workers = Number(draft.scan_workers) || 4;
      patch.min_match_score = Number(draft.min_match_score) || 60;
      patch.tag_write = draft.tag_write;
      patch.rename_audio_with_lrc = draft.rename_audio_with_lrc;
      patch.write_instrumental_lrc = draft.write_instrumental_lrc;
      patch.verify_skip_instrumental = draft.verify_skip_instrumental;
      patch.providers = draft.providers;
    }
    if (!section || section === "sec-lyric") {
      patch.providers = draft.providers;
      patch.existing_compare = draft.existing_compare;
      patch.lrclib = { contact: draft.lrclib_contact.trim(), app_id: draft.lrclib_app_id.trim() || "MusicLibDoc" };
    }
    if (!section || section === "sec-alias") {
      patch.artist_alias_seed = draft.artist_alias_seed;
      patch.artist_aliases = draft.artist_aliases;
    }
    if (!section || section === "sec-org") {
      org.inbox = draft.inbox.trim();
      org.root = draft.root.trim();
      org.template = draft.template.trim();
      org.style = draft.style.trim();
      org.overwrite = draft.overwrite;
      org.auto_ingest = draft.auto_ingest;
      org.auto_ingest_delay = Number(draft.auto_ingest_delay) || 120;
      org.reuse_album_dir = draft.reuse_album_dir;
      org.delete_source = draft.delete_source;
      org.verify_integrity = draft.verify_integrity;
      org.ffmpeg_path = draft.ffmpeg_path.trim();
      patch.organize = org;
    }
    if (!section || section === "sec-net") {
      // 代理为只写字段：GET 不回传明文，留空+不勾选清除=保留旧值。
      const proxy = draft.proxy.trim();
      if (proxy) net.proxy = proxy;
      if (draft.proxy_clear) net.proxy_clear = true;
      net.prefer_ipv4 = draft.prefer_ipv4;
      patch.net = net;
      // 后端按字符串数组校验；之前发的是 textarea 的多行字符串，
      // trusted_proxies 会被逐行丢弃、gateway_admins 变成含换行的整串永不匹配。
      patch.trusted_proxies = draft.trusted_proxies
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean);
      patch.gateway_admins = draft.gateway_admins
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean);
    }
    if (!section || section === "sec-account") {
      // 渠道按后端真实支持的两种走布尔开关：旧页面把 Bark / Telegram 的地址
      // 写进 wecom_webhook，后端根本没有这两个渠道，只会静默失效。
      notify.email_enabled = draft.notify_email;
      notify.email_tls = draft.email_tls;
      notify.wecom_enabled = draft.notify_wecom;
      notify.on_download = draft.on_download;
      notify.on_auto = draft.on_auto;
      notify.on_error = draft.on_error;
      notify.on_ingest = draft.on_ingest;
      notify.email_host = draft.email_host.trim();
      notify.email_user = draft.email_user.trim();
      notify.email_from = draft.email_from.trim();
      notify.email_to = draft.email_to.trim();
      notify.email_port = Number(draft.email_port) || 465;
      // 两个只写字段：空串表示保留旧值，只有真填了才覆盖。
      if (draft.email_pass.trim()) notify.email_pass = draft.email_pass.trim();
      if (draft.wecom_webhook.trim()) notify.wecom_webhook = draft.wecom_webhook.trim();
      patch.notify = notify;
    }
    if (!section || section === "sec-auto") {
      auto.enabled = draft.auto_scrape;
      auto.max_batch = Number(draft.auto_scrape_batch) || 200;
      patch.auto_scrape = auto;
      watch.enabled = draft.watch;
      watch.debounce_seconds = Number(draft.watch_debounce) || 30;
      patch.watch = watch;
    }
    try {
      await post("/api/config", patch);
      useUi.getState().toastOk("已保存");
      // 只清掉本次保存的段；其它段还有未保存草稿时，不能拿服务器新值把它们覆盖掉。
      const remaining = new Set(dirty);
      if (section) remaining.delete(section);
      else remaining.clear();
      setDirty(remaining);
      try {
        const fresh = await get<Config>("/api/config");
        useLibrary.setState({ config: fresh });
        setDraft(remaining.size ? mergeDirtyDraft(toDraft(fresh), draft, remaining) : null);
      } catch {
        // 读回失败时：单段保存保留草稿内容不动；整页保存至少把已保存段落的脏标记清掉。
        if (!section) setDraft(null);
      }
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  /** 改密码必须带当前密码：后端比对新旧并校验身份，只发新密码必然 403。 */
  const changePassword = async () => {
    try {
      await post("/api/password", { password, current_password: currentPass });
      useUi.getState().toastOk("密码已修改，请重新登录");
      setPassword("");
      setCurrentPass("");
    } catch (e) {
      useUi.getState().toastErr(`改密码失败：${(e as Error).message}`);
    }
  };

  const logout = async () => {
    if (!window.confirm(t("退出登录？退出后需要重新输入账号密码。"))) return;
    try {
      await post("/api/logout", {});
    } catch {
      /* 退出接口失败也照样跳登录页，服务端会话可能已失效 */
    }
    window.location.replace("/login.html");
  };

  const testNotify = async () => {
    setNotifyBusy(true);
    try {
      const r = await post<Record<string, unknown>>("/api/notify/test", {});
      useUi.getState().toastOk(asText(r.message) || "测试通知已发送");
    } catch (e) {
      useUi.getState().toastErr(`测试通知失败：${(e as Error).message}`);
    } finally {
      setNotifyBusy(false);
    }
  };

  const dirtyAny = dirty.size > 0;
  const providerKeys = useMemo(() => Object.keys(draft?.providers || {}), [draft]);
  const presets = styleInfo?.presets || [];
  const matchedPreset = presets.find((p) => p.key === draft?.style || p.name === draft?.style);
  const detected = styleInfo?.detected;
  const applyPreset = (p?: OrganizePreset) => {
    setDraft((d) => (d ? { ...d, style: p?.key || "", template: p?.template || d.template } : d));
    setDirty((s) => new Set(s).add("sec-org"));
  };

  if (!draft) {
    return (
      <section className="pane">
        <header className="pane-head">
          <div>
            <h2>{__t("设置面板")}</h2>
            <p className="muted">{__t("正在读取配置…")}</p>
          </div>
        </header>
      </section>
    );
  }

  return (
    <section className="pane">
      <header className="pane-head">
        <div>
          <h2>{__t("设置面板")}</h2>
          <p className="muted">{__t("改完点「保存」；每段可单独保存，维护类动作点一下立即执行。")}</p>
        </div>
        {!viewer ? (
          <div className="pane-actions">
            <button
              className="btn ghost"
              onClick={() => {
                if (cfg) {
                  setDraft(toDraft(cfg));
                  setDirty(new Set());
                }
              }}
            >
              {__t("放弃改动")}</button>
            <button className="btn primary" disabled={saving || !dirtyAny} onClick={() => void save()}>
              {__t("保存全部")}</button>
          </div>
        ) : null}
      </header>

      <nav className="subnav">
        {SECTIONS.map((s) => (
          <button
            key={s.id}
            className="chip"
            onClick={() => document.getElementById(s.id)?.scrollIntoView({ behavior: "smooth", block: "start" })}
          >
            {__t(s.label)}
          </button>
        ))}
      </nav>

      <div className="settings">
        <section id="sec-skin" className="card-sec">
          <h3 className="section-title">{__t("皮肤与外观")}</h3>
          <Field label={__t("皮肤模式")} hint={__t("内置浅色、深色 2 套默认皮肤；跟随系统会随设备深浅色自动切换。")}>
            <div className="chips">
              {(
                [
                  ["auto", "跟随系统"],
                  ["light", "浅色"],
                  ["dark", "深色"],
                ] as const
              ).map(([v, label]) => (
                <button
                  key={v}
                  type="button"
                  className={`chip ${skinTheme === v ? "active" : ""}`}
                  onClick={() => setSkinTheme(v)}
                >
                  {__t(label)}
                </button>
              ))}
            </div>
          </Field>
          <Field label={__t("主题色")} hint={__t("影响按钮、链接、选中态与毛玻璃背景光斑；也可用取色器自定义任意颜色。")}>
            <div className="skin-swatches">
              {ACCENT_PRESETS.map((p) => (
                <button
                  key={p.key}
                  type="button"
                  className={`skin-swatch ${accent.toLowerCase() === p.color ? "on" : ""}`}
                  onClick={() => setAccent(p.color)}
                >
                  <i style={{ background: p.color }} />
                  {__t(p.label)}
                </button>
              ))}
              <label className="skin-swatch">
                <input
                  type="color"
                  value={accent}
                  aria-label={__t("自定义主题色")}
                  onChange={(e) => setAccent(e.target.value)}
                  style={{ width: 20, height: 20, padding: 0, border: "none", background: "transparent" }}
                />
                {__t("自定义")}</label>
            </div>
          </Field>
          <Field label={__t("透明度")} hint={__t("100% 为标准扁平不透明；调低后侧栏与卡片变为半透明毛玻璃（Apple 风格）。")}>
            <div className="skin-row">
              <input
                className="skin-slider"
                type="range"
                min={30}
                max={100}
                step={1}
                value={Math.round(opacity * 100)}
                aria-label={__t("界面透明度")}
                onChange={(e) => setOpacity(Number(e.target.value) / 100)}
              />
              <span className="skin-opacity-num">{__t(Math.round(opacity * 100))}%</span>
              <button type="button" className="btn" onClick={resetSkin}>
                {__t("恢复默认")}</button>
            </div>
          </Field>
        </section>
        <section id="sec-lib" className="card-sec">
          <h3 className="section-title">{__t("音乐库")}</h3>
          <Field label={__t("音乐库目录")} hint={__t("每行一个绝对路径；扫描只读这些目录。")}>
            <textarea className="input mono" rows={3} value={draft.music_dirs} onChange={(e) => set("music_dirs", e.target.value, "sec-lib")} />
          </Field>
          <Field label={__t("排除目录")} hint={__t("每行一个，命中前缀的目录不扫描。")}>
            <textarea className="input mono" rows={2} value={draft.exclude_dirs} onChange={(e) => set("exclude_dirs", e.target.value, "sec-lib")} />
          </Field>
          <label className="check">
            <input type="checkbox" checked={draft.skip_hidden} onChange={(e) => set("skip_hidden", e.target.checked, "sec-lib")} />
            {__t("跳过隐藏文件与隐藏目录")}</label>
          {!viewer ? (
            <div className="pane-actions">
              <button className="btn primary" disabled={saving} onClick={() => void save("sec-lib")}>
                {__t("保存音乐库")}</button>
            </div>
          ) : null}
          <h4 className="sub-title">{__t("目录自检与统计")}</h4>
          <DirProbePanel />
          <TopDirsPanel />
        </section>

        <section id="sec-scan" className="card-sec">
          <h3 className="section-title">{__t("扫描与标签")}</h3>
          <div className="grid-2">
            <Field label={__t("扫描并发")} hint={__t("0 = 按机器自动；机械盘建议 2–4，SSD 可到 8。")}>
              <input type="number" className="input" min={0} max={8} value={draft.scan_workers} onChange={(e) => set("scan_workers", Number(e.target.value), "sec-scan")} />
            </Field>
            <Field label={__t("最低匹配分")} hint={__t("自动匹配专辑的及格线，越高越保守。")}>
              <input type="number" className="input" min={0} max={100} value={draft.min_match_score} onChange={(e) => set("min_match_score", Number(e.target.value), "sec-scan")} />
            </Field>
          </div>
          <label className="check">
            <input type="checkbox" checked={draft.tag_write} onChange={(e) => set("tag_write", e.target.checked, "sec-scan")} />
            {__t("允许写回标签（关闭后改标签只改数据库）")}</label>
          <label className="check">
            <input type="checkbox" checked={draft.rename_audio_with_lrc} onChange={(e) => set("rename_audio_with_lrc", e.target.checked, "sec-scan")} />
            {__t("歌词文件改名时同步音频文件名")}</label>
          <label className="check">
            <input type="checkbox" checked={draft.write_instrumental_lrc} onChange={(e) => set("write_instrumental_lrc", e.target.checked, "sec-scan")} />
            {__t("给纯音乐写「纯音乐」占位歌词")}</label>
          <label className="check">
            <input type="checkbox" checked={draft.verify_skip_instrumental} onChange={(e) => set("verify_skip_instrumental", e.target.checked, "sec-scan")} />
            {__t("无损检测跳过纯音乐")}</label>
          {!viewer ? (
            <div className="pane-actions">
              <button className="btn primary" disabled={saving} onClick={() => void save("sec-scan")}>
                {__t("保存扫描设置")}</button>
            </div>
          ) : null}
          <h4 className="sub-title">{__t("扫描诊断")}</h4>
          <ScanSkippedPanel />
        </section>

        <section id="sec-org" className="card-sec">
          <h3 className="section-title">{__t("整理规则")}</h3>
          <div className="grid-2">
            <Field label={__t("待整理目录")} hint={__t("新文件先丢这里，整理只从这里往外搬。")}>
              <input className="input mono" value={draft.inbox} onChange={(e) => set("inbox", e.target.value, "sec-org")} />
            </Field>
            <Field label={__t("目标音乐库")} hint={__t("整理后的落点，必须在音乐库目录内。")}>
              <input className="input mono" value={draft.root} onChange={(e) => set("root", e.target.value, "sec-org")} />
            </Field>
            <Field
              label={__t("命名风格")}
              hint={__t(matchedPreset?.note || "选择内置风格会把模板填进「命名模板」；没有选择时只用当前模板。")}
            >
              <select
                className="input"
                value={matchedPreset?.key || ""}
                onChange={(e) => applyPreset(presets.find((p) => p.key === e.target.value))}
              >
                <option value="">{__t("自定义（按当前模板）")}</option>
                {presets.map((p) => (
                  <option key={p.key || p.name} value={p.key}>
                    {__t(p.name)}{__t(p.key ? `（${p.key}）` : "")}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={__t("命名模板")} hint={__t("支持 {artist} {album} {title} {track} 等占位符；选命名风格会自动填成对应模板，也可手动改。")}>
              <input className="input mono" value={draft.template} onChange={(e) => set("template", e.target.value, "sec-org")} />
            </Field>
            <Field label={__t("同名文件处理")} hint={__t("三态：仅替换较差音质 / 永不覆盖 / 总是覆盖。")}>
              <select className="input" value={draft.overwrite} onChange={(e) => set("overwrite", e.target.value, "sec-org")}>
                <option value="quality">{__t("仅替换较差音质")}</option>
                <option value="never">{__t("永不覆盖")}</option>
                <option value="always">{__t("总是覆盖")}</option>
              </select>
            </Field>
            <Field label={__t("ffmpeg 路径")} hint={__t("留空用内置检测；填绝对路径可指定自编译版本。")}>
              <input className="input mono" value={draft.ffmpeg_path} onChange={(e) => set("ffmpeg_path", e.target.value, "sec-org")} />
            </Field>
          </div>
          {detected?.template ? (
            <div className="row-inline wrap detected-style">
              <span className="muted">
                {__t("当前库形状：")}{__t(detected.note || "命中多数派路径")}（{__t(detected.matched || 0)}/{__t(detected.total || 0)} {__t(" 条）")}</span>
              <button
                className="btn tiny ghost"
                hidden={viewer}
                onClick={() => {
                  setDraft((d) => (d ? { ...d, style: "", template: detected.template || d.template } : d));
                  setDirty((s) => new Set(s).add("sec-org"));
                }}
              >
                {__t("套用到命名模板")}</button>
            </div>
          ) : null}
          <label className="check">
            <input type="checkbox" checked={draft.reuse_album_dir} onChange={(e) => set("reuse_album_dir", e.target.checked, "sec-org")} />
            {__t("复用已有专辑目录（不另建同名新目录）")}</label>
          <label className="check">
            <input type="checkbox" checked={draft.auto_ingest} onChange={(e) => set("auto_ingest", e.target.checked, "sec-org")} />
            {__t("待整理目录有变化时自动整理")}</label>
          <div className="grid-2">
            <Field label={__t("自动整理延迟（秒）")} hint={__t("文件还在写入时先等一等（30–3600 秒）。")}>
              <input type="number" className="input" min={30} max={3600} value={draft.auto_ingest_delay} onChange={(e) => set("auto_ingest_delay", Number(e.target.value), "sec-org")} />
            </Field>
          </div>
          <label className="check">
            <input type="checkbox" checked={draft.delete_source} onChange={(e) => set("delete_source", e.target.checked, "sec-org")} />
            {__t("整理成功后删除源文件（危险，默认关闭）")}</label>
          <label className="check">
            <input type="checkbox" checked={draft.verify_integrity} onChange={(e) => set("verify_integrity", e.target.checked, "sec-org")} />
            {__t("入库前后做完整性校验")}</label>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-org")}>
              {__t("保存整理规则")}</button>
          </div>
        </section>

        <section id="sec-lyric" className="card-sec">
          <h3 className="section-title">{__t("歌词来源")}</h3>
          <div className="checks">
            {providerKeys.map((k) => (
              <label key={k} className="check">
                <input
                  type="checkbox"
                  checked={!!draft.providers[k]}
                  onChange={(e) => set("providers", { ...draft.providers, [k]: e.target.checked }, "sec-lyric")}
                />
                {__t(k)}
              </label>
            ))}
          </div>
          <div className="grid-2">
            <Field label={__t("已有歌词的处理")} hint={__t("auto = 只在明显更优时替换；always = 每次覆盖；off = 有歌词就跳过。")}>
              <select className="input" value={draft.existing_compare} onChange={(e) => set("existing_compare", e.target.value, "sec-lyric")}>
                <option value="auto">{__t("仅明显更优时替换")}</option>
                <option value="always">{__t("总是重新下载覆盖")}</option>
                <option value="off">{__t("已有歌词就跳过")}</option>
              </select>
            </Field>
            <Field label={__t("LRCLIB 联系邮箱")} hint={__t("LRCLIB 要求带联系方式，否则会被限速。")}>
              <input className="input" value={draft.lrclib_contact} onChange={(e) => set("lrclib_contact", e.target.value, "sec-lyric")} />
            </Field>
            <Field label="LRCLIB App ID" hint={__t("默认 MusicLibDoc；会作为 App-Id 请求头发给 LRCLIB。")}>
              <input className="input mono" value={draft.lrclib_app_id} onChange={(e) => set("lrclib_app_id", e.target.value, "sec-lyric")} />
            </Field>
          </div>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-lyric")}>
              {__t("保存歌词设置")}</button>
          </div>
        </section>

        <section id="sec-alias" className="card-sec">
          <h3 className="section-title">{__t("歌手与归类")}</h3>
          <label className="check">
            <input type="checkbox" checked={draft.artist_alias_seed} onChange={(e) => set("artist_alias_seed", e.target.checked, "sec-alias")} />
            {__t("自动套用内置中英文别名清单")}</label>
          <Field label={__t("手工别名清单")} hint={__t("每行「别名 = 主名」；手工项优先于内置清单，最多 500 行。")}>
            <textarea className="input mono" rows={4} value={draft.artist_aliases} onChange={(e) => set("artist_aliases", e.target.value, "sec-alias")} />
          </Field>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-alias")}>
              {__t("保存别名")}</button>
          </div>
          <h4 className="sub-title">{__t("联网查询别名")}</h4>
          <AliasSuggestPanel
            onApply={(lines) => {
              const merged = new Set(
                (draft.artist_aliases + "\n" + lines.join("\n"))
                  .split("\n")
                  .map((x) => x.trim())
                  .filter(Boolean),
              );
              set("artist_aliases", Array.from(merged).join("\n"), "sec-alias");
            }}
          />
          <h4 className="sub-title">{__t("歌手地区分配")}</h4>
          <RegionsPanel />
        </section>

        <section id="sec-net" className="card-sec">
          <h3 className="section-title">{__t("网络与 Cookie")}</h3>
          <div className="grid-2">
            <Field label={__t("HTTP 代理")} hint={__t("留空表示保留已保存的代理；填写新值覆盖。")}>
              <textarea
                className="input mono"
                rows={2}
                value={draft.proxy}
                disabled={draft.proxy_clear}
                placeholder={draft.proxy_set && !draft.proxy_clear ? __t("已保存（留空保留）") : undefined}
                onChange={(e) => {
                  const v = e.target.value;
                  set("proxy", v, "sec-net");
                  if (v.trim()) set("proxy_clear", false, "sec-net");
                }}
              />
              {draft.proxy_set ? (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={draft.proxy_clear}
                    onChange={(e) => {
                      set("proxy_clear", e.target.checked, "sec-net");
                      if (e.target.checked) set("proxy", "", "sec-net");
                    }}
                  />
                  {__t("清除已保存的代理")}
                </label>
              ) : null}
            </Field>
            <Field label={__t("可信反向代理")} hint={__t("每行一个 CIDR / IP；只有来自这些地址的 X-Forwarded-For 才认。")}>
              <textarea className="input mono" rows={2} value={draft.trusted_proxies} onChange={(e) => set("trusted_proxies", e.target.value, "sec-net")} />
            </Field>
            <Field label={__t("网关管理员名单")} hint={__t("每行一个飞牛用户 id 或用户名；空表示只认 X-Trim-Isadmin。")}>
              <textarea className="input mono" rows={2} value={draft.gateway_admins} onChange={(e) => set("gateway_admins", e.target.value, "sec-net")} />
            </Field>
          </div>
          <label className="check">
            <input type="checkbox" checked={draft.prefer_ipv4} onChange={(e) => set("prefer_ipv4", e.target.checked, "sec-net")} />
            {__t("优先使用 IPv4（IPv6 不通时减少等待）")}</label>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-net")}>
              {__t("保存网络设置")}</button>
          </div>
          <h4 className="sub-title">{__t("平台接口体检")}</h4>
          <SourcesProbePanel />
          <h4 className="sub-title">{__t("网络连通性")}</h4>
          <NetProbePanel />
          <h4 className="sub-title">{__t("平台 Cookie")}</h4>
          <CookiePanel />
        </section>

        <section id="sec-account" className="card-sec">
          <h3 className="section-title">{__t("账号与通知")}</h3>
          <div className="grid-2">
            <Field label={__t("登录用户名")}>
              <input className="input" value={draft.login_username} readOnly />
            </Field>
            <Field label={__t("监听端口")} hint={__t("端口写在部署层 port 文件里，这里只读展示。")}>
              <input className="input" value={cfg?.listen_port ? String(cfg.listen_port) : "—"} readOnly />
            </Field>
          </div>
          <Field label={__t("改密码")} hint={__t("必须填当前密码做校验；改完当前会话会失效，需要重新登录。")}>
            <div className="row-inline wrap">
              <input className="input" type="password" placeholder={__t("当前密码")} value={currentPass} onChange={(e) => setCurrentPass(e.target.value)} />
              <input className="input" type="password" placeholder={__t("新密码（至少 8 位）")} value={password} onChange={(e) => setPassword(e.target.value)} />
              <button className="btn" disabled={!password || !currentPass || saving} hidden={viewer} onClick={() => void changePassword()}>
                {__t("修改")}</button>
              <button className="btn ghost" hidden={viewer} onClick={() => void logout()}>
                {__t("退出登录")}</button>
            </div>
          </Field>

          <h4 className="sub-title">{__t("邮件通知")}</h4>
          <label className="check">
            <input type="checkbox" checked={draft.notify_email} onChange={(e) => set("notify_email", e.target.checked, "sec-account")} />
            {__t("启用 SMTP 邮件通知")}</label>
          {draft.notify_email ? (
            <>
              <div className="grid-2">
                <Field label={__t("SMTP 服务器")}>
                  <input className="input mono" placeholder="smtp.qq.com" value={draft.email_host} onChange={(e) => set("email_host", e.target.value, "sec-account")} />
                </Field>
                <Field label={__t("端口")}>
                  <input type="number" className="input" min={1} max={65535} value={draft.email_port} onChange={(e) => set("email_port", Number(e.target.value), "sec-account")} />
                </Field>
                <Field label={__t("账号")}>
                  <input className="input mono" value={draft.email_user} onChange={(e) => set("email_user", e.target.value, "sec-account")} />
                </Field>
                <Field label={__t("授权码 / 密码")} hint={__t("只写字段：留空表示沿用已保存的，不回显。")}>
                  <input className="input mono" type="password" placeholder={__t("留空沿用已保存")} value={draft.email_pass} onChange={(e) => set("email_pass", e.target.value, "sec-account")} />
                </Field>
                <Field label={__t("发件人")}>
                  <input className="input mono" value={draft.email_from} onChange={(e) => set("email_from", e.target.value, "sec-account")} />
                </Field>
                <Field label={__t("收件人")} hint={__t("多个收件人用逗号分隔。")}>
                  <input className="input mono" value={draft.email_to} onChange={(e) => set("email_to", e.target.value, "sec-account")} />
                </Field>
              </div>
              <label className="check">
                <input type="checkbox" checked={draft.email_tls} onChange={(e) => set("email_tls", e.target.checked, "sec-account")} />
                {__t("使用 TLS 加密连接")}</label>
            </>
          ) : null}

          <h4 className="sub-title">{__t("企业微信通知")}</h4>
          <label className="check">
            <input type="checkbox" checked={draft.notify_wecom} onChange={(e) => set("notify_wecom", e.target.checked, "sec-account")} />
            {__t("启用企业微信机器人")}</label>
          {draft.notify_wecom ? (
            <Field label={__t("Webhook 地址")} hint={__t("只写字段：留空沿用已保存的；粘贴新地址才覆盖。")}>
              <input
                className="input mono"
                placeholder={__t(cfg?.notify?.wecom_webhook_set ? "已保存（留空沿用）" : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…")}
                value={draft.wecom_webhook}
                onChange={(e) => set("wecom_webhook", e.target.value, "sec-account")}
              />
            </Field>
          ) : null}

          <h4 className="sub-title">{__t("通知时机")}</h4>
          <div className="checks">
            <label className="check">
              <input type="checkbox" checked={draft.on_download} onChange={(e) => set("on_download", e.target.checked, "sec-account")} />
              {__t("下载歌词结束")}</label>
            <label className="check">
              <input type="checkbox" checked={draft.on_auto} onChange={(e) => set("on_auto", e.target.checked, "sec-account")} />
              {__t("自动处理结束")}</label>
            <label className="check">
              <input type="checkbox" checked={draft.on_error} onChange={(e) => set("on_error", e.target.checked, "sec-account")} />
              {__t("出现错误时")}</label>
            <label className="check">
              <input type="checkbox" checked={draft.on_ingest} onChange={(e) => set("on_ingest", e.target.checked, "sec-account")} />
              {__t("有新文件入库")}</label>
          </div>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-account")}>
              {__t("保存账号与通知")}</button>
            <button className="btn ghost" disabled={notifyBusy} hidden={viewer} onClick={() => void testNotify()}>
              {__t("发送测试通知")}</button>
          </div>
          <p className="muted">{__t("测试通知按当前已保存的配置发；改完字段要先保存再测。")}</p>
        </section>

        <section id="sec-auto" className="card-sec">
          <h3 className="section-title">{__t("自动刮削")}</h3>
          <label className="check">
            <input type="checkbox" checked={draft.auto_scrape} onChange={(e) => set("auto_scrape", e.target.checked, "sec-auto")} />
            {__t("定时自动处理新增与变更的曲目")}</label>
          <div className="grid-2">
            <Field label={__t("单批上限")} hint={__t("一轮最多处理多少首，避免一次扫爆平台接口。")}>
              <input type="number" className="input" min={1} max={1000} value={draft.auto_scrape_batch} onChange={(e) => set("auto_scrape_batch", Number(e.target.value), "sec-auto")} />
            </Field>
            <Field label={__t("目录监听防抖（秒）")} hint={__t("文件还在拷贝时先等，5–300 秒。")}>
              <input type="number" className="input" min={5} max={300} value={draft.watch_debounce} onChange={(e) => set("watch_debounce", Number(e.target.value), "sec-auto")} />
            </Field>
          </div>
          <label className="check">
            <input type="checkbox" checked={draft.watch} onChange={(e) => set("watch", e.target.checked, "sec-auto")} />
            {__t("监听音乐库目录变化（远程挂载没有 inotify，需要手动「立即检查」）")}</label>
          <div className="pane-actions">
            <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-auto")}>
              {__t("保存自动刮削")}</button>
            <AutoScrapePanel />
          </div>
        </section>

        <section id="sec-maint" className="card-sec">
          <h3 className="section-title">{__t("缓存与日志")}</h3>
          <CachePanel />
          <CoverDiagPanel />
          <LogsPanel />
          <h4 className="sub-title">{__t("更新与恢复")}</h4>
          <UpdatePanel version={version} />
          <RestorePanel />
        </section>
      </div>
    </section>
  );
}

/** last_run 可能是 Unix 秒/毫秒时间戳，直接显示会看到一串数字；统一成本地时间。 */
function fmtRunTime(v: unknown): string {
  const n = typeof v === "number" ? v : Number(v);
  if (!n || !Number.isFinite(n)) return asText(v);
  const d = new Date(n < 1e12 ? n * 1000 : n);
  return Number.isNaN(d.getTime()) ? asText(v) : d.toLocaleString();
}

/** 自动刮削状态 + 立即检查：状态只读，POST 才真跑一轮。 */
function AutoScrapePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [state, setState] = useState<Record<string, unknown> | null>(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setState(await get<Record<string, unknown>>("/api/auto-scrape"));
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const runNow = async () => {
    setBusy(true);
    try {
      const r = await post<Record<string, unknown>>("/api/auto-scrape", {});
      useUi.getState().toastOk(asText(r.message) || "已开始一轮自动检查");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="panel-actions inline">
      <span className="badge badge-muted">
        {state
          ? __t("上次 {time} · {status}", {
              time: fmtRunTime(state.last_run) || "—",
              status: asText(state.last_status) ? __t(asText(state.last_status)) : __t("未运行"),
            })
          : __t("状态读取中…")}
      </span>
      <button className="btn ghost" disabled={busy} hidden={viewer} onClick={() => void runNow()}>
        {__t("立即检查新增 / 变更")}</button>
    </div>
  );
}
