/** 后端 JSON 的类型声明。字段名与 /api/* 原样对齐，后端契约变了自己跟着改。 */

export type Issue = {
  code: string;
  label?: string;
  level?: "high" | "major" | "warn" | "info" | string;
  fix?: string;
  detail?: string;
};

export type Track = {
  id: string;
  album_id: string;
  album_name: string;
  album_dir: string;
  album_display?: string;
  artist: string;
  title: string;
  name?: string;
  track_no?: string;
  disc?: string;
  duration?: number;
  status: string;
  issues?: Issue[];
  issue_count?: number;
  lrc_path?: string;
  lrc_lines?: number;
  lrc_name?: string;
  path?: string;
  instrumental?: boolean;
  instrumental_by?: string;
  fixed_actions?: string[];
  /** 无损结论：后端字段是 level（ok / suspect / fake / unknown），不是 verdict。 */
  lossless?: {
    level?: string;
    cutoff_hz?: number;
    nyquist_hz?: number;
    cliff_db?: number;
    hf_db?: number;
    eff_bits?: number;
    reasons?: string[];
    analyzed_at?: string;
    at?: number;
  } | null;
  tag_title?: string;
  tag_artist?: string;
  tag_album?: string;
  inline_key?: string;
};

export type AlbumStats = {
  tracks?: number;
  missing?: number;
  bad?: number;
  warn?: number;
  info?: number;
  ok?: number;
  issues?: number;
  verified?: number;
  verify_bad?: number;
};

export type Album = {
  id: string;
  name: string;
  artist: string;
  artist_id: string;
  cover?: string;
  dir?: string;
  dir_name?: string;
  year?: number;
  state?: string;
  stats?: AlbumStats;
  track_ids?: string[];
  tracks?: Track[];
  platform_id?: string;
  ambiguous?: boolean;
  single?: boolean;
  tag_locked?: boolean;
  merged_ids?: string[];
  meta_score?: number;
  songs_total?: number;
  tracks_total?: number;
  suggest?: unknown;
};

/** /api/library 的 artists 项：id/name 是展示用的，albums 已内联整张专辑。 */
export type Artist = {
  id: string;
  name?: string;
  cover?: string;
  album_count?: number;
  album_ids?: string[];
  albums?: Album[];
};

export type Library = {
  albums: Album[];
  artists?: Artist[];
  orphan_count?: number;
  updated?: number;
};

export type Stats = {
  tracks?: number;
  missing?: number;
  bad?: number;
  warn?: number;
  info?: number;
  ok?: number;
  instrumental?: number;
  orphan_lrc?: number;
  updated?: number;
};

export type JobStage = { code?: string; message?: string; params?: Record<string, unknown>; t?: string; kind?: string };

/** /api/job、/api/jobs、/api/status 里任务快照的形状（字段都按需取）。 */
export type Job = {
  id: string;
  kind?: string;
  title?: string;
  status?: string;
  stage?: string;
  message?: string;
  message_code?: string;
  message_params?: Record<string, unknown>;
  title_code?: string;
  title_params?: Record<string, unknown>;
  progress?: number;
  total?: number;
  done?: number;
  elapsed?: number;
  event_seq?: number;
  log_seq?: number;
  queue_pos?: number | null;
  events?: JobStage[];
  logs?: Array<{ l?: string; m?: string; t?: string }>;
  summary?: Record<string, unknown>;
  live_items?: unknown[];
  /** 扫描类任务专用：这次扫描是否为全量。取消后「继续」要沿用同一标志。 */
  full?: boolean;
};

/** 任务是否仍处于活动状态（含正在停止的 cancelling），用于统一轮询与刷新行为。 */
export function isJobActive(status?: string | null): boolean {
  return status === "running" || status === "queued" || status === "cancelling";
}

export type AuditItem = {
  action: string;
  action_code?: string;
  detail?: string;
  status?: number | string;
  target?: string;
  time?: string;
  unix?: number;
  user?: string;
};

/**
 * 通知配置。字段名以服务端 /api/config 的 notify 段为准：
 * 邮箱一套 email_*，企业微信一套 wecom_*，另有四个触发时机开关。
 * 两个口令字段（email_pass / wecom_webhook）是只写字段，GET 不回传明文，
 * 只回 email_pass_set / wecom_webhook_set 告诉前端「已保存」。
 */
export type NotifyConfig = {
  channel?: string;
  email_enabled?: boolean;
  email_host?: string;
  email_port?: number;
  email_tls?: boolean;
  email_user?: string;
  email_pass?: string;
  email_pass_set?: boolean;
  email_from?: string;
  email_to?: string;
  wecom_enabled?: boolean;
  wecom_webhook?: string;
  wecom_webhook_set?: boolean;
  bark_url?: string;
  telegram_token?: string;
  telegram_chat?: string;
  on_download?: boolean;
  on_auto?: boolean;
  on_error?: boolean;
  on_ingest?: boolean;
};

/** 网络段：代理是只写字段，proxy_set 表示服务端已存有代理。 */
export type NetConfig = {
  proxy?: string;
  proxy_set?: boolean;
  proxy_clear?: boolean;
  prefer_ipv4?: boolean;
};

/** 自动刮削：定时处理新增与变更的曲目。 */
export type AutoScrapeConfig = {
  enabled?: boolean;
  max_batch?: number;
  last_run?: number;
  last_status?: string;
  [k: string]: unknown;
};

/** 目录监听：enabled 打开 inotify，debounce_seconds 是落盘防抖。 */
export type WatchConfig = {
  enabled?: boolean;
  debounce_seconds?: number;
};

/** LRCLIB 要求带联系方式，app_id 会作为 App-Id 请求头。 */
export type LrclibConfig = {
  contact?: string;
  app_id?: string;
};

export type OrganizeCategory = { dir?: string; keywords?: string[]; script?: string };

export type OrganizeConfig = {
  enabled?: boolean;
  inbox?: string;
  root?: string;
  style?: string;
  template?: string;
  overwrite?: string;
  delete_source?: boolean;
  reuse_album_dir?: boolean;
  auto_ingest?: boolean;
  auto_ingest_delay?: number;
  verify_integrity?: boolean;
  ffmpeg_path?: string;
  ledger_batch?: number;
  categories?: OrganizeCategory[];
  regions?: Record<string, unknown>;
};

/** /api/organize/style：内置命名风格与从现有库反推的形状。 */
export type OrganizePreset = {
  key?: string;
  name?: string;
  template?: string;
  note?: string;
  [k: string]: unknown;
};

export type OrganizeDetectedStyle = {
  template?: string;
  ratio?: number;
  matched?: number;
  total?: number;
  note?: string;
  samples?: string[];
  [k: string]: unknown;
};

export type OrganizeStyleInfo = {
  presets?: OrganizePreset[];
  root?: string;
  tracks?: number;
  detected?: OrganizeDetectedStyle;
  [k: string]: unknown;
};

export type Config = {
  music_dirs?: string[];
  /** 库内目录软链（软链专辑）显式允许指向的真实目录；空表示仅允许指向已配置音乐根内。 */
  allowed_symlink_dirs?: string[];
  exclude_dirs?: string[];
  min_match_score?: number;
  artist_aliases?: string[];
  artist_alias_seed?: boolean;
  rename_audio_with_lrc?: boolean;
  write_instrumental_lrc?: boolean;
  verify_skip_instrumental?: boolean;
  skip_hidden?: boolean;
  scan_workers?: number;
  /** 扫描节流档位：full 全速 / balanced 均衡 / gentle 温和。 */
  scan_pace?: string;
  tag_write?: boolean;
  providers?: Record<string, boolean>;
  organize?: OrganizeConfig;
  notify?: NotifyConfig;
  net?: NetConfig;
  watch?: WatchConfig;
  lrclib?: LrclibConfig;
  auto_scrape?: AutoScrapeConfig;
  /** 只有来自这些 CIDR / IP 的 X-Forwarded-For 才认。 */
  trusted_proxies?: string[];
  /** 网关管理员名单：飞牛用户 id 或用户名。 */
  gateway_admins?: string[];
  jobs?: Record<string, unknown>;
  cookies?: Record<string, unknown>;
  username?: string;
  /** 当前进程实际监听的端口。 */
  listen_port?: number;
  /** 下次启动使用的已保存端口；与 listen_port 不同表示需要重启。 */
  listen_port_saved?: number;
  listen_port_restart_required?: boolean;
};

export type IntakeItem = {
  id?: string;
  at?: number | string;
  track_id?: string;
  album?: string;
  album_key?: string;
  title?: string;
  artist?: string;
  path?: string;
  src?: string;
  dst?: string;
  status?: string;
  /** 人工确认标记："" 或缺失 = 待确认，"ok" = 已确认。 */
  review?: string;
  time?: string;
  /** 崩溃恢复待核对项：后端禁止撤销/改路径，界面只保留确认与忽略。 */
  path_locked?: boolean;
  note?: string;
  note_parts?: Array<{ text?: string; code?: string }>;
  size?: number;
  size_unknown?: boolean;
  [k: string]: unknown;
};

export type IntakePayload = {
  items: IntakeItem[];
  total?: number;
  queue?: number;
  confirmed?: number;
  offset?: number;
  has_more?: boolean;
  truncated?: boolean;
};

export type CueItem = {
  cue?: string;
  src?: string;
  album?: string;
  artist?: string;
  tracks?: number;
  ok?: boolean;
  reason?: string;
  mode?: "split" | "tag" | string;
  audio?: string;
  out_dir?: string;
  files?: string[];
  error?: string;
  error_code?: string;
  [k: string]: unknown;
};

/** 整理执行说明中的一段：note 是中文兜底，展示优先按 note_code 本地化。 */
export type OrganizeNotePart = {
  note_code?: string;
  text?: string;
  note_params?: Record<string, unknown>;
};

/** /api/organize/one、/api/intake/move 等单条执行结果。 */
export type OrganizeOutcomeReply = {
  ok?: boolean;
  status?: string;
  note?: string;
  note_code?: string;
  note_params?: Record<string, unknown>;
  note_parts?: OrganizeNotePart[];
  ledger_warning?: string;
  ledger_warning_code?: string;
  ledger_warning_params?: Record<string, unknown>;
  /** 改路径落位后旧位置文件仍在。除同目录改名外，服务端不会补扫旧目录；同目录改名时残留旧文件仍可能被补扫到，按警告手动删除。 */
  old_source_kept?: boolean;
  [k: string]: unknown;
};

/** /api/organize/preview 的一行：目标路径是算出来的，不代表文件已经动过。 */
export type OrganizeRow = {
  src?: string;
  dst?: string;
  dir?: string;
  name?: string;
  ext?: string;
  conflict?: string;
  verdict?: string;
  reason?: string;
  quality?: string;
  target_quality?: string;
  title?: string;
  artist?: string;
  album_artist?: string;
  album?: string;
  track?: string;
  disc?: string;
  year?: string;
  category?: string;
  size?: number;
  duration?: number;
  notes?: string[];
  dir_hint?: string;
  reused?: string;
  blocked?: boolean;
  read_error_code?: "format_mismatch" | "read_failed" | string;
  read_error?: string;
  lyric?: string;
  cover?: string;
  warn?: boolean;
};

export type OrganizePreview = {
  dry_run?: boolean;
  inbox?: string;
  root?: string;
  template?: string;
  overwrite?: boolean;
  items?: OrganizeRow[];
  summary?: {
    total?: number;
    ready?: number;
    warned?: number;
    conflicts?: number;
    uncertain?: number;
    inbox_total?: number;
    limit?: number;
    truncated?: boolean;
  };
  warnings?: string[];
};

export type Spectrum = {
  ok?: boolean;
  points?: Array<{ hz?: number; db?: number }>;
  freqs?: number[];
  dbs?: number[];
  /** 全曲谱面（/api/track/fullspectrum）：平均曲线用 db，时频谱用 data（base64 的 w×h 字节）。 */
  db?: number[];
  data?: string;
  width?: number;
  height?: number;
  rate?: number;
  seconds?: number;
  nyquist_hz?: number;
  /** 这次现算的结论与曲库里已存的结论，后端字段都是 level。 */
  level?: string;
  stored_level?: string;
  cutoff_hz?: number;
  channel?: string;
  reasons?: string[];
  [k: string]: unknown;
};
