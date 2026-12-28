/**
 * 设置页的表单模型：草稿类型、配置 → 草稿、按段合并、保存补丁。
 *
 * 只放纯函数，不碰 React，便于逐段校验「改动落在哪个配置键上」。
 */
import type { Config } from "../../api/types";

export type Draft = {
  music_dirs: string;
  allowed_symlink_dirs: string;
  exclude_dirs: string;
  skip_hidden: boolean;
  scan_workers: number;
  scan_pace: string;
  min_match_score: number;
  tag_write: boolean;
  rename_audio_with_lrc: boolean;
  write_instrumental_lrc: boolean;
  verify_skip_instrumental: boolean;
  providers: Record<string, boolean>;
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
  ledger_batch: number;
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

/**
 * 出厂默认值：**必须与 `internal/store/config_defaults.go` 一致**。
 *
 * 服务端 LoadConfig 会把 defaultConfig() 与磁盘内容合并，所以正常情况下这些键
 * 一定存在；这张表是给「键缺失」（旧配置、只读访客拿到的裁剪配置）兜底用的。
 * 两边对不上时的后果是：界面显示一种状态，扫描/通知按另一种状态跑。
 * 其中 scan_workers=0 有专门含义（后端 scanWorkerCount 把 <=0 当 4）。
 */
const DEFAULTS = {
  skip_hidden: true,
  scan_workers: 0,
  scan_pace: "balanced",
  min_match_score: 65,
  tag_write: false,
  rename_audio_with_lrc: false,
  write_instrumental_lrc: true,
  verify_skip_instrumental: true,
  overwrite: "quality",
  auto_ingest_delay: 120,
  reuse_album_dir: true,
  verify_integrity: true,
  ledger_batch: 20,
  artist_alias_seed: true,
  prefer_ipv4: true,
  email_port: 465,
  email_tls: true,
  on_download: true,
  on_auto: true,
  on_error: true,
  on_ingest: false,
  auto_scrape: false,
  auto_scrape_batch: 200,
  watch: true,
  watch_debounce: 30,
} as const;

/** 布尔字段：值不是布尔就按出厂默认（不要用 `!!`，它会把「未设置」一律当关）。 */
const flagOf = (v: unknown, dflt: boolean) => (typeof v === "boolean" ? v : dflt);

export function toDraft(cfg: Config): Draft {
  const org = cfg.organize || {};
  const notify = cfg.notify || {};
  const net = cfg.net || {};
  const auto = cfg.auto_scrape || {};
  const watch = cfg.watch || {};
  const lrclib = cfg.lrclib || {};
  return {
    music_dirs: (cfg.music_dirs || []).join("\n"),
    allowed_symlink_dirs: (cfg.allowed_symlink_dirs || []).join("\n"),
    exclude_dirs: (cfg.exclude_dirs || []).join("\n"),
    skip_hidden: flagOf(cfg.skip_hidden, DEFAULTS.skip_hidden),
    scan_workers: numOr(cfg.scan_workers, DEFAULTS.scan_workers),
    scan_pace: String(cfg.scan_pace || DEFAULTS.scan_pace),
    // 出厂值 65（store/config_defaults.go）；这里曾写 60，与后端默认对不上。
    min_match_score: numOr(cfg.min_match_score, DEFAULTS.min_match_score),
    tag_write: flagOf(cfg.tag_write, DEFAULTS.tag_write),
    rename_audio_with_lrc: flagOf(cfg.rename_audio_with_lrc, DEFAULTS.rename_audio_with_lrc),
    write_instrumental_lrc: flagOf(cfg.write_instrumental_lrc, DEFAULTS.write_instrumental_lrc),
    verify_skip_instrumental: flagOf(cfg.verify_skip_instrumental, DEFAULTS.verify_skip_instrumental),
    providers: {
      ...Object.fromEntries(Object.entries(cfg.providers || {}).map(([k, v]) => [k, !!v])),
      kugou: !!cfg.providers?.kugou,
      kuwo: !!cfg.providers?.kuwo,
      qq: !!cfg.providers?.qq,
      netease: !!cfg.providers?.netease,
      lrclib: !!cfg.providers?.lrclib,
    },
    lrclib_contact: String(lrclib.contact || ""),
    lrclib_app_id: String(lrclib.app_id || "MusicLibDoc"),
    inbox: org.inbox || "",
    root: org.root || "",
    template: org.template || "",
    style: org.style || "",
    // overwrite 是三态字符串（quality / never / always），按真实类型读，
    // 避免保存后因类型不符被服务端丢弃。
    overwrite: String(org.overwrite || DEFAULTS.overwrite),
    auto_ingest: !!org.auto_ingest,
    auto_ingest_delay: numOr(org.auto_ingest_delay, DEFAULTS.auto_ingest_delay),
    reuse_album_dir: flagOf(org.reuse_album_dir, DEFAULTS.reuse_album_dir),
    delete_source: !!org.delete_source,
    verify_integrity: flagOf(org.verify_integrity, DEFAULTS.verify_integrity),
    ledger_batch: Math.min(200, Math.max(1, Math.trunc(numOr(org.ledger_batch, DEFAULTS.ledger_batch)))),
    ffmpeg_path: org.ffmpeg_path || "",
    artist_alias_seed: flagOf(cfg.artist_alias_seed, DEFAULTS.artist_alias_seed),
    artist_aliases: (cfg.artist_aliases || []).join("\n"),
    proxy: "",
    proxy_set: !!net.proxy_set,
    proxy_clear: false,
    prefer_ipv4: flagOf(net.prefer_ipv4, DEFAULTS.prefer_ipv4),
    trusted_proxies: (cfg.trusted_proxies || []).join("\n"),
    gateway_admins: (cfg.gateway_admins || []).join("\n"),
    login_username: cfg.username || "",
    notify_email: !!notify.email_enabled,
    email_host: String(notify.email_host || ""),
    email_port: numOr(notify.email_port, DEFAULTS.email_port) || DEFAULTS.email_port,
    email_tls: flagOf(notify.email_tls, DEFAULTS.email_tls),
    email_user: String(notify.email_user || ""),
    email_pass: "",
    email_from: String(notify.email_from || ""),
    email_to: String(notify.email_to || ""),
    notify_wecom: !!notify.wecom_enabled,
    wecom_webhook: "",
    on_download: flagOf(notify.on_download, DEFAULTS.on_download),
    on_auto: flagOf(notify.on_auto, DEFAULTS.on_auto),
    on_error: flagOf(notify.on_error, DEFAULTS.on_error),
    on_ingest: flagOf(notify.on_ingest, DEFAULTS.on_ingest),
    auto_scrape: flagOf(auto.enabled, DEFAULTS.auto_scrape),
    auto_scrape_batch: numOr(auto.max_batch, DEFAULTS.auto_scrape_batch) || DEFAULTS.auto_scrape_batch,
    watch: flagOf(watch.enabled, DEFAULTS.watch),
    watch_debounce: numOr(watch.debounce_seconds, DEFAULTS.watch_debounce) || DEFAULTS.watch_debounce,
  };
}

/** 每段保存时读取的草稿字段：保存某一段后，其它仍有未保存改动的段要按原样保留。 */
const SECTION_FIELDS = {
  "sec-skin": [],
  "sec-maint": [],
  "sec-lib": ["music_dirs", "allowed_symlink_dirs", "exclude_dirs", "skip_hidden"],
  "sec-scan": [
    "scan_workers", "scan_pace", "min_match_score", "tag_write", "rename_audio_with_lrc",
    "write_instrumental_lrc", "verify_skip_instrumental",
  ],
  "sec-org": [
    "inbox", "root", "template", "style", "overwrite", "auto_ingest", "auto_ingest_delay",
    "reuse_album_dir", "delete_source", "verify_integrity", "ledger_batch", "ffmpeg_path",
  ],
  "sec-lyric": ["providers", "lrclib_contact", "lrclib_app_id"],
  "sec-alias": ["artist_alias_seed", "artist_aliases"],
  "sec-net": ["proxy", "proxy_set", "proxy_clear", "prefer_ipv4", "trusted_proxies", "gateway_admins"],
  "sec-account": [
    "login_username", "notify_email", "email_host", "email_port", "email_tls", "email_user", "email_pass", "email_from",
    "email_to", "notify_wecom", "wecom_webhook", "on_download", "on_auto", "on_error", "on_ingest",
  ],
  "sec-auto": ["auto_scrape", "auto_scrape_batch", "watch", "watch_debounce"],
} satisfies Record<SectionId, readonly (keyof Draft)[]>;

/**
 * 编译期守卫：Draft 的每个字段都必须登记在某一段里。
 *
 * 漏登记不会报运行时错误，只会让「保存这一段后保留其它段草稿」少保留一个字段，
 * 而且只有用户刚好同时改了两段才会发现。这里让它变成编译错误。
 */
type OwnedField = (typeof SECTION_FIELDS)[SectionId][number];
type Expect<T extends true> = T;
/** 导出只为让断言参与编译：结果恒为 true，漏登记字段时这里直接报错。 */
export type DraftFieldsAllOwned = Expect<Exclude<keyof Draft, OwnedField> extends never ? true : false>;

/** 把服务器返回的新配置转成草稿，再叠回其它未保存段的本地改动。 */
export function mergeDirtyDraft(base: Draft, cur: Draft, dirty: Set<SectionId>): Draft {
  const out = { ...base };
  const rec = out as unknown as Record<string, unknown>;
  dirty.forEach((sec) => {
    SECTION_FIELDS[sec].forEach((k) => {
      rec[k] = cur[k];
    });
  });
  return out;
}

export const SECTIONS = [
  { id: "sec-skin", label: "ui.settings.nav_skin" },
  { id: "sec-lib", label: "ui.settings.nav_library" },
  { id: "sec-scan", label: "ui.settings.nav_scan" },
  { id: "sec-org", label: "ui.settings.nav_organize" },
  { id: "sec-lyric", label: "ui.settings.nav_lyric" },
  { id: "sec-alias", label: "ui.settings.nav_alias" },
  { id: "sec-net", label: "ui.settings.nav_net" },
  { id: "sec-account", label: "ui.settings.nav_account" },
  { id: "sec-auto", label: "ui.settings.nav_auto" },
  { id: "sec-maint", label: "ui.settings.nav_maint" },
] as const satisfies ReadonlyArray<{ id: string; label: import("../../i18n").MessageKey }>;

/** 通知测试等接口的结果可能带 message；统一取一个能看懂的字符串。 */
export const asText = (v: unknown) => (v == null ? "" : String(v));

/** 段 id 只从 SECTIONS 推导：新增/改名一段，所有引用处编译期报错。 */
export type SectionId = (typeof SECTIONS)[number]["id"];

/** 两个草稿字段是否「没变」：providers 是对象，按内容比；其余都是原始值。 */
const sameField = (a: unknown, b: unknown): boolean => {
  if (a === b) return true;
  if (a && b && typeof a === "object" && typeof b === "object") return JSON.stringify(a) === JSON.stringify(b);
  return false;
};

/**
 * 保存返回后还该算哪些段「未保存」。
 *
 * 请求发出后表单没有锁，用户能继续输入。若拿「点保存那一刻」的脏集合直接做减法，
 * 期间的新输入会被服务端回读值覆盖，脏标记也没了——用户既看不到未保存提示，
 * 也找不回刚敲的内容。所以只清「内容跟发出去的一模一样」的段。
 */
export function dirtyAfterSave(sent: Draft, cur: Draft, dirty: Set<SectionId>, section?: SectionId): Set<SectionId> {
  const next = new Set(dirty);
  const scope: readonly SectionId[] = section ? [section] : SECTIONS.map((s) => s.id);
  scope.forEach((sec) => {
    if (SECTION_FIELDS[sec].every((k) => sameField(cur[k], sent[k]))) next.delete(sec);
  });
  return next;
}

/** 每一段的公共契约：草稿、改字段、按段保存、保存中、只读访客。 */
export type SectionProps = {
  draft: Draft;
  set: <K extends keyof Draft>(key: K, value: Draft[K], section: SectionId) => void;
  save: (section?: SectionId) => Promise<void>;
  saving: boolean;
  viewer: boolean;
};

/** 数值字段的安全取值：非数字才回落，0 是合法值（别用 `||`，它会把 0 当成空）。 */
const numOr = (v: unknown, fallback: number) => {
  const n = Number(v);
  return Number.isFinite(n) && v !== "" && v !== null ? n : fallback;
};

/** 与后端一致的取整区间（`store/config_patch.go` 的 patchScores / patchScanWorkers）。 */
const clampInt = (v: unknown, min: number, max: number, fallback: number) => {
  const n = numOr(v, fallback);
  return Math.min(max, Math.max(min, Math.trunc(n)));
};

/**
 * 生成按段保存的补丁。section 为空表示整页保存。
 *
 * 只发本次改动涉及的段：cookies 等前端不该碰的字段不会被旧值覆盖回去。
 */
export function buildPatch(draft: Draft, section?: string): Record<string, unknown> {
  const patch: Record<string, unknown> = {};
  const org: Record<string, unknown> = {};
  const notify: Record<string, unknown> = {};
  const net: Record<string, unknown> = {};
  const auto: Record<string, unknown> = {};
  const watch: Record<string, unknown> = {};
  if (!section || section === "sec-lib") {
    patch.music_dirs = draft.music_dirs.split("\n").map((s) => s.trim()).filter(Boolean);
    patch.allowed_symlink_dirs = draft.allowed_symlink_dirs.split("\n").map((s) => s.trim()).filter(Boolean);
    patch.exclude_dirs = draft.exclude_dirs.split("\n").map((s) => s.trim()).filter(Boolean);
    patch.skip_hidden = draft.skip_hidden;
  }
  if (!section || section === "sec-scan") {
    // 并发 0 是「按默认」的合法取值（后端 scanWorkerCount 把 <=0 当 4），
    // 不能用 `|| 4` 把用户显式填的 0 改成 4——那会让界面上的 0 永远存不下来。
    patch.scan_workers = clampInt(draft.scan_workers, 0, 8, 4);
    patch.scan_pace = draft.scan_pace;
    // 匹配分 0 同样合法（后端接受 0 = 不看分数），缺省回落到出厂值 65。
    patch.min_match_score = clampInt(draft.min_match_score, 0, 100, 65);
    patch.tag_write = draft.tag_write;
    patch.rename_audio_with_lrc = draft.rename_audio_with_lrc;
    patch.write_instrumental_lrc = draft.write_instrumental_lrc;
    patch.verify_skip_instrumental = draft.verify_skip_instrumental;
  }
  if (!section || section === "sec-lyric") {
    patch.providers = draft.providers;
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
    org.ledger_batch = clampInt(draft.ledger_batch, 1, 200, 20);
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
    // 渠道按后端真实支持的两种走布尔开关：email_* 与 wecom_*。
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
  return patch;
}
