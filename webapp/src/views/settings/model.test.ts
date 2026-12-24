/**
 * 设置页纯函数的行为锁。
 *
 * 只测「改错了会让用户看到错结果」的地方：
 *   - toDraft 的默认值（漏了默认值，老配置会显示成空）；
 *   - buildPatch 的段过滤（按段保存时把别的段也带上，会用旧值覆盖回去）；
 *   - 只写字段（密码 / Webhook / 代理）空值不能下发，否则等于清空；
 *   - mergeDirtyDraft 只保留脏段，否则后台刷新会吃掉用户正在改的字。
 *
 * 不测的：SECTION_FIELDS 的完备性由编译期断言 DraftFieldsAllOwned 保证，
 * 运行期没有可断言的实体（它没导出，导出反而会变成死导出）。
 */
import { describe, expect, it } from "vitest";
import type { Config } from "../../api/types";
import { asText, buildPatch, dirtyAfterSave, mergeDirtyDraft, SECTIONS, toDraft, type Draft, type SectionId } from "./model";

const draft = (cfg: Config = {}): Draft => toDraft(cfg);

describe("toDraft：默认值", () => {
  it("空配置给出一套与后端一致的默认值", () => {
    const d = draft();
    // scan_workers 出厂是 0（后端 scanWorkerCount 把 <=0 当 4），不是 4。
    expect(d.scan_workers).toBe(0);
    expect(d.scan_pace).toBe("balanced");
    expect(d.min_match_score).toBe(65);
    expect(d.overwrite).toBe("quality");
    expect(d.auto_ingest_delay).toBe(120);
    expect(d.email_port).toBe(465);
    expect(d.lrclib_app_id).toBe("MusicLibDoc");
    expect(d.auto_scrape_batch).toBe(200);
    expect(d.watch_debounce).toBe(30);
    expect(d.music_dirs).toBe("");
    expect(d.artist_aliases).toBe("");
  });

  it("缺键时的布尔值等于后端出厂默认（逐一对照 config_defaults.go）", () => {
    const d = draft();
    // 出厂是关的：写回标签、歌词改名、自动入库、自动刮削、企业微信/邮件通知本身。
    expect(d.tag_write).toBe(false);
    expect(d.rename_audio_with_lrc).toBe(false);
    expect(d.auto_ingest).toBe(false);
    expect(d.auto_scrape).toBe(false);
    expect(d.notify_email).toBe(false);
    expect(d.notify_wecom).toBe(false);
    // 出厂是开的：跳过隐藏、纯音乐占位歌词、无损检测跳过纯音乐、复用专辑目录、
    // 入库前完整解码、内置别名清单、IPv4 优先、邮件 TLS、目录监听，以及三条通知时机。
    expect(d.skip_hidden).toBe(true);
    expect(d.write_instrumental_lrc).toBe(true);
    expect(d.verify_skip_instrumental).toBe(true);
    expect(d.reuse_album_dir).toBe(true);
    expect(d.verify_integrity).toBe(true);
    expect(d.artist_alias_seed).toBe(true);
    expect(d.prefer_ipv4).toBe(true);
    expect(d.email_tls).toBe(true);
    expect(d.watch).toBe(true);
    expect(d.on_download).toBe(true);
    expect(d.on_auto).toBe(true);
    expect(d.on_error).toBe(true);
    // 出厂是关：新文件入库通知。
    expect(d.on_ingest).toBe(false);
  });

  it("显式 false 要压过默认 true", () => {
    const d = draft({
      tag_write: false,
      verify_skip_instrumental: false,
      notify: { email_tls: false },
      net: { prefer_ipv4: false },
      auto_scrape: { enabled: false },
    });
    expect(d.tag_write).toBe(false);
    expect(d.verify_skip_instrumental).toBe(false);
    expect(d.email_tls).toBe(false);
    expect(d.prefer_ipv4).toBe(false);
    expect(d.auto_scrape).toBe(false);
  });

  it("数组字段拼成多行文本", () => {
    const d = draft({
      music_dirs: ["/vol1/music", "/vol2/music"],
      allowed_symlink_dirs: ["/vol3/pool"],
      exclude_dirs: ["/vol1/music/@eaDir"],
      trusted_proxies: ["10.0.0.0/8"],
      gateway_admins: ["admin"],
    });
    expect(d.music_dirs).toBe("/vol1/music\n/vol2/music");
    expect(d.allowed_symlink_dirs).toBe("/vol3/pool");
    expect(d.exclude_dirs).toBe("/vol1/music/@eaDir");
    expect(d.trusted_proxies).toBe("10.0.0.0/8");
    expect(d.gateway_admins).toBe("admin");
  });

  it("只写字段一律清空，代理的「已保存」靠 proxy_set 单独表达", () => {
    const d = draft({
      net: { proxy: "http://127.0.0.1:7890", proxy_set: true },
      notify: { email_pass: "should-not-reach-the-input", wecom_webhook: "https://qyapi/x" },
    });
    expect(d.proxy).toBe("");
    expect(d.proxy_set).toBe(true);
    expect(d.proxy_clear).toBe(false);
    expect(d.email_pass).toBe("");
    expect(d.wecom_webhook).toBe("");
  });

  it("overwrite 是三态字符串，不能当布尔读", () => {
    expect(draft({ organize: { overwrite: "never" } }).overwrite).toBe("never");
    expect(draft({ organize: { overwrite: "always" } }).overwrite).toBe("always");
    expect(draft({ organize: {} }).overwrite).toBe("quality");
  });

  it("providers 缺项按关闭处理", () => {
    const d = draft({ providers: { kugou: true } });
    expect(d.providers).toEqual({ kugou: true, kuwo: false, qq: false, netease: false, lrclib: false });
  });
});

describe("buildPatch：按段保存", () => {
  it("只发本段字段，其它段一个都不带", () => {
    const patch = buildPatch(draft(), "sec-lib");
    expect(Object.keys(patch).sort()).toEqual(["allowed_symlink_dirs", "exclude_dirs", "music_dirs", "skip_hidden"]);
  });

  it("providers 只归歌词段，保存扫描段不会顺带提交歌词来源改动", () => {
    const base = draft();
    const d = { ...base, providers: { ...base.providers, kugou: true } };
    expect(buildPatch(d, "sec-scan").providers).toBeUndefined();
    expect(buildPatch(d, "sec-lyric").providers).toEqual(d.providers);
    expect(buildPatch(d).providers).toEqual(d.providers);
  });

  it("账号段不会顺手把网络段和整理段发上去", () => {
    const patch = buildPatch(draft(), "sec-account");
    expect(patch.notify).toBeDefined();
    expect(patch.net).toBeUndefined();
    expect(patch.organize).toBeUndefined();
    expect(patch.auto_scrape).toBeUndefined();
    expect(patch.watch).toBeUndefined();
    expect(patch.music_dirs).toBeUndefined();
  });

  it("整页保存带齐所有段", () => {
    const patch = buildPatch(draft());
    for (const k of [
      "music_dirs", "allowed_symlink_dirs", "exclude_dirs", "skip_hidden", "scan_workers", "scan_pace", "min_match_score",
      "tag_write", "rename_audio_with_lrc", "write_instrumental_lrc", "verify_skip_instrumental",
      "providers", "lrclib", "artist_alias_seed", "artist_aliases",
      "organize", "net", "trusted_proxies", "gateway_admins", "notify", "auto_scrape", "watch",
    ]) {
      expect(patch[k], k).toBeDefined();
    }
  });

  it("多行输入按行去空白、丢空行", () => {
    const d = { ...draft(), music_dirs: "  /a  \n\n/b\n   \n" };
    expect(buildPatch(d, "sec-lib").music_dirs).toEqual(["/a", "/b"]);
  });

  it("并发与匹配分的 0 是合法值，原样下发", () => {
    // scan_workers=0 表示「用默认并发」（后端按 4 跑），min_match_score=0 表示不看分数。
    // 之前用 `Number(x) || 默认` 会把这两个 0 改掉，界面上填的 0 永远存不下来。
    const d = { ...draft(), scan_workers: 0, min_match_score: 0 };
    const p = buildPatch(d);
    expect(p.scan_workers).toBe(0);
    expect(p.min_match_score).toBe(0);
  });

  it("并发与匹配分按后端区间夹住，非数字才回落", () => {
    expect(buildPatch({ ...draft(), scan_workers: 99 }).scan_workers).toBe(8);
    expect(buildPatch({ ...draft(), scan_workers: -3 }).scan_workers).toBe(0);
    expect(buildPatch({ ...draft(), min_match_score: 120 }).min_match_score).toBe(100);
    expect(buildPatch({ ...draft(), min_match_score: -1 }).min_match_score).toBe(0);
    expect(buildPatch({ ...draft(), scan_workers: Number.NaN }).scan_workers).toBe(4);
    expect(buildPatch({ ...draft(), min_match_score: Number.NaN }).min_match_score).toBe(65);
  });

  it("其余数值字段为 0 时仍回落默认", () => {
    const d = {
      ...draft(),
      auto_ingest_delay: 0, email_port: 0, auto_scrape_batch: 0, watch_debounce: 0,
    };
    const p = buildPatch(d);
    expect((p.organize as Record<string, unknown>).auto_ingest_delay).toBe(120);
    expect((p.notify as Record<string, unknown>).email_port).toBe(465);
    expect((p.auto_scrape as Record<string, unknown>).max_batch).toBe(200);
    expect((p.watch as Record<string, unknown>).debounce_seconds).toBe(30);
  });

  it("只写字段空着就不下发（否则等于把旧值清掉）", () => {
    const p = buildPatch(draft(), "sec-net");
    expect((p.net as Record<string, unknown>).proxy).toBeUndefined();
    const n = buildPatch(draft(), "sec-account").notify as Record<string, unknown>;
    expect(n.email_pass).toBeUndefined();
    expect(n.wecom_webhook).toBeUndefined();
  });

  it("只写字段填了就下发，并去掉首尾空白", () => {
    const d = { ...draft(), proxy: "  http://127.0.0.1:7890 ", email_pass: " p@ss ", wecom_webhook: " https://qyapi/x " };
    expect((buildPatch(d, "sec-net").net as Record<string, unknown>).proxy).toBe("http://127.0.0.1:7890");
    const n = buildPatch(d, "sec-account").notify as Record<string, unknown>;
    expect(n.email_pass).toBe("p@ss");
    expect(n.wecom_webhook).toBe("https://qyapi/x");
  });

  it("勾了清除代理就只发 proxy_clear，不发空 proxy", () => {
    const net = buildPatch({ ...draft(), proxy_clear: true }, "sec-net").net as Record<string, unknown>;
    expect(net.proxy_clear).toBe(true);
    expect(net.proxy).toBeUndefined();
  });

  it("trusted_proxies / gateway_admins 发数组而不是整段字符串", () => {
    const d = { ...draft(), trusted_proxies: "10.0.0.0/8\n 192.168.0.0/16 ", gateway_admins: "admin\nops" };
    const p = buildPatch(d, "sec-net");
    expect(p.trusted_proxies).toEqual(["10.0.0.0/8", "192.168.0.0/16"]);
    expect(p.gateway_admins).toEqual(["admin", "ops"]);
  });
});

describe("mergeDirtyDraft", () => {
  it("只保留脏段的本地改动，其它段吃服务端新值", () => {
    const base = { ...draft(), music_dirs: "/server/new", scan_workers: 8 };
    const cur = { ...draft(), music_dirs: "/local/edit", scan_workers: 2 };
    const out = mergeDirtyDraft(base, cur, new Set(["sec-scan"]));
    expect(out.scan_workers).toBe(2);
    expect(out.music_dirs).toBe("/server/new");
  });

  it("多段同时脏时逐段保留", () => {
    const base = { ...draft(), music_dirs: "/server", email_host: "server-smtp" };
    const cur = { ...draft(), music_dirs: "/local", email_host: "local-smtp" };
    const out = mergeDirtyDraft(base, cur, new Set(["sec-lib", "sec-account"]));
    expect(out.music_dirs).toBe("/local");
    expect(out.email_host).toBe("local-smtp");
  });

  it("没有脏段时结果等于入参 base，且不改动入参", () => {
    const base = { ...draft(), music_dirs: "/server" };
    const cur = { ...draft(), music_dirs: "/local" };
    const out = mergeDirtyDraft(base, cur, new Set());
    expect(out).toEqual(base);
    expect(base.music_dirs).toBe("/server");
    expect(out).not.toBe(base);
  });
});

describe("整页往返", () => {
  /**
   * 服务端会把多行文本的别名拆成数组并丢掉无效行（`store/config_patch.go`
   * 的 patchArtistAliases：按行拆、trim、丢掉空行 / # 注释 / 不含 = 的行）。
   * 补丁不是直接当 Config 用，这里照抄那一步，否则往返必然对不上。
   */
  const sanitizeAliases = (raw: unknown): string[] =>
    String(raw ?? "")
      .split("\n")
      .map((s) => s.trim())
      .filter((s) => s !== "" && !s.startsWith("#") && /[=＝]/.test(s));

  it("toDraft → buildPatch → 读回，除只写与展示字段外完全一致", () => {
    const src: Config = {
      music_dirs: ["/vol1/music"],
      exclude_dirs: ["/vol1/music/@eaDir"],
      skip_hidden: true,
      scan_workers: 6,
      scan_pace: "gentle",
      min_match_score: 75,
      tag_write: false,
      providers: { kugou: true, kuwo: false, qq: true, netease: true, lrclib: false },
      organize: {
        inbox: "/vol1/inbox", root: "/vol1/music", template: "{artist}/{album}", style: "pop",
        overwrite: "never", auto_ingest: true, auto_ingest_delay: 30, reuse_album_dir: false,
        delete_source: true, verify_integrity: false, ffmpeg_path: "/usr/bin/ffmpeg",
      },
      notify: {
        email_enabled: true, email_host: "smtp.example.com", email_port: 587, email_tls: true,
        email_user: "u", email_from: "from@example.com", email_to: "to@example.com",
        wecom_enabled: true, on_download: true, on_error: true,
      },
      net: { prefer_ipv4: false, proxy_set: true },
      trusted_proxies: ["10.0.0.0/8"],
      gateway_admins: ["admin"],
      lrclib: { contact: "me@example.com", app_id: "MLD" },
      auto_scrape: { enabled: false, max_batch: 50 },
      watch: { enabled: true, debounce_seconds: 5 },
      artist_alias_seed: false,
      artist_aliases: ["周杰伦 = Jay Chou"],
      username: "fanyan",
    } as Config;
    const d = toDraft(src);
    const sent = buildPatch(d);
    const cfg = { ...sent, artist_aliases: sanitizeAliases(sent.artist_aliases) } as Config;
    const back = toDraft(cfg);
    // 只写字段（proxy / email_pass / wecom_webhook）GET 不回传，
    // proxy_set 与 login_username 是展示用（后者在页面上 readOnly），
    // proxy_clear 是一次性指令，都不参与往返比对。
    const skip = new Set(["proxy", "proxy_set", "proxy_clear", "email_pass", "wecom_webhook", "login_username"]);
    const diff = Object.keys(d)
      .filter((k) => !skip.has(k))
      .filter((k) => JSON.stringify((d as Record<string, unknown>)[k]) !== JSON.stringify((back as Record<string, unknown>)[k]));
    expect(diff).toEqual([]);
  });
});

describe("SECTIONS 与 asText", () => {
  it("段 id 唯一且都以 sec- 开头", () => {
    const ids = SECTIONS.map((s) => s.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids.every((id) => id.startsWith("sec-"))).toBe(true);
    expect(ids.length).toBe(10);
  });

  it("asText 把空值收成空串", () => {
    expect(asText(null)).toBe("");
    expect(asText(undefined)).toBe("");
    expect(asText(0)).toBe("0");
    expect(asText("已保存")).toBe("已保存");
  });
});

/**
 * 保存期间用户还能继续输入（表单没锁）。这里锁住「哪些段算脏」的判定：
 * 判错就会出现「刚敲的内容被服务端回读值覆盖，且未保存提示消失」。
 */
describe("dirtyAfterSave：保存返回后的脏标记", () => {
  it("期间没新输入：只清本次保存的段", () => {
    const sent = draft();
    const dirty = new Set<SectionId>(["sec-scan"]);
    const left = dirtyAfterSave(sent, sent, dirty, "sec-scan");
    expect([...left]).toEqual([]);
  });

  it("期间改了同一段的字段：该段仍算脏", () => {
    const sent = draft();
    const cur = { ...sent, min_match_score: 80 };
    const left = dirtyAfterSave(sent, cur, new Set(["sec-scan"]), "sec-scan");
    expect([...left]).toEqual(["sec-scan"]);
  });

  it("期间改了别的段：别的段本来就脏，保存这一段不影响它", () => {
    const sent = draft();
    const cur = { ...sent, music_dirs: "/music/new" };
    const left = dirtyAfterSave(sent, cur, new Set(["sec-scan", "sec-lib"]), "sec-scan");
    expect([...left].sort()).toEqual(["sec-lib"]);
  });

  it("整页保存期间改了某段：只有那一段留在脏集合里", () => {
    const sent = draft();
    const cur = { ...sent, wecom_webhook: "https://example/x" };
    const left = dirtyAfterSave(sent, cur, new Set(["sec-scan", "sec-account"]), undefined);
    expect([...left]).toEqual(["sec-account"]);
  });

  it("providers 是对象，按内容比较：同值的新对象不算改", () => {
    const sent = draft();
    const cur = { ...sent, providers: { ...sent.providers } };
    const left = dirtyAfterSave(sent, cur, new Set(["sec-lyric"]), "sec-lyric");
    expect([...left]).toEqual([]);
  });
});
