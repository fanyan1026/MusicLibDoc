/**
 * 网络与平台诊断面板：接口体检、网络探测、Cookie 检测与清除。
 *
 * 提供接口体检、网络探测、Cookie 检测与清除等动作；配置项（代理 / 优先 IPv4 / 可信代理）由
 * SettingsView 的表单保存，本文件只做动作。
 */
import { useEffect, useState } from "react";
import { get, post } from "../../api/client";
import { Field } from "../../components";
import { useUi } from "../../stores/ui";
import { useAuth } from "../../stores/auth";
import { t, trText } from "../../i18n";

const s = (v: unknown) => (v == null ? "" : String(v));

type Row = Record<string, unknown>;
type SourceItem = { name?: string; label?: string; cookie_key?: string; cookie_hint?: string; enabled?: boolean };

/** 接口体检：并发打全部歌词源，可能要十几秒，只由用户点按钮触发。 */
export function SourcesProbePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [data, setData] = useState<Row | null>(null);
  const [busy, setBusy] = useState(false);

  const run = async () => {
    setBusy(true);
    try {
      setData(await post<Row>("/api/sources/probe", {}));
      useUi.getState().toastOk("接口体检完成");
    } catch (e) {
      useUi.getState().toastErr(`接口体检失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const sources = (data?.sources as Row) || {};
  const sample = (data?.sample as Row) || {};
  const keys = Object.keys(sample).filter((k) => !k.endsWith("_lyric") && !k.endsWith("_state") && k !== "timeout");

  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={busy} hidden={viewer} onClick={() => void run()}>
          {t(busy ? "ui.settings_net_panels.checking" : "ui.settings_net_panels.endpoint_check_search_one_song")}
        </button>
        {data?.probe_note ? <span className="muted">{trText(s(data.probe_note))}</span> : null}
      </div>
      {data ? (
        <>
          <ul className="mini-list">
            {keys.map((k) => {
              const st = (sources[k] as Row) || {};
              const hits = Number(sample[k]) || 0;
              const lyric = !!sample[`${k}_lyric`];
              const state = s(sample[`${k}_state`]);
              // 分片翻译：模板 "搜到 {hits} 条{extra}" 会把 extra 当用户数据原样代入，
            // 「· 歌词可取」这类固定后缀要自己走一次词典，不能塞进 extra。
            const badge: [string, string] = state === "timeout" ? ["badge-warn", t("ui.settings_net_panels.timed_out_no_result")] : hits > 0 ? ["badge-ok", t("ui.settings_net_panels.found", { hits }) + t(lyric ? "ui.settings_net_panels.lyrics_available" : "ui.settings_net_panels.lyrics_unavailable")] : ["badge-bad", t("ui.settings_net_panels.not_found")];
              return (
                <li key={k}>
                  <span>{trText(s(st.label) || k)}</span> <span className="mono muted">{k}</span>{" "}
                  <span className={`badge ${badge[0]}`}>{badge[1]}</span>
                </li>
              );
            })}
          </ul>
          <p className="muted">{t("ui.settings_net_panels.all_5_lyrics_sources_perform")}</p>
        </>
      ) : null}
    </div>
  );
}

/** 网络诊断：直连平台域名的 TCP 连通性与耗时。 */
export function NetProbePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [data, setData] = useState<Row | null>(null);
  const [busy, setBusy] = useState(false);

  const run = async () => {
    setBusy(true);
    try {
      setData(await post<Row>("/api/netprobe", {}));
    } catch (e) {
      useUi.getState().toastErr(`网络诊断失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const rows = (data?.rows as Row[]) || [];
  return (
    <div className="panel-actions">
      <div className="row-inline wrap">
        <button className="btn ghost" disabled={busy} hidden={viewer} onClick={() => void run()}>
          {t(busy ? "ui.settings_net_panels.diagnosing" : "ui.settings_net_panels.run_network_diagnosis")}
        </button>
        {data ? <span className="muted">{trText(s(data.verdict))}</span> : null}
      </div>
      {rows.length ? (
        <ul className="mini-list">
          {rows.map((r, i) => {
            const tcp = (r.tcp4 as Row) || {};
            const ok = !!tcp.ok;
            return (
              <li key={`${s(r.host)}-${i}`}>
                <span className="mono">{s(r.host)}</span>{" "}
                <span className={`badge ${ok ? "badge-ok" : "badge-bad"}`}>{ok ? t("ui.settings_net_panels.tcp_ok_ms", { ms: Number(tcp.ms) || 0 }) : t("ui.settings_net_panels.unreachable")}</span>
                {!ok && tcp.err ? <span className="muted"> {trText(s(tcp.err))}</span> : null}
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}

/** Cookie：只看是否已保存（长度），不回显明文；可输入新值临时检测或清除。 */
export function CookiePanel() {
  const viewer = useAuth((s) => s.viewer);
  const [list, setList] = useState<SourceItem[]>([]);
  const [saved, setSaved] = useState<Row>({});
  const [inputs, setInputs] = useState<Record<string, string>>({});
  const [results, setResults] = useState<Row>({});
  const [busy, setBusy] = useState("");

  const load = async () => {
    try {
      const src = await get<{ list?: SourceItem[] }>("/api/sources");
      setList((src.list || []).filter((x) => !!x.cookie_key));
      const cfg = await get<{ cookies?: Row }>("/api/config");
      setSaved(cfg.cookies || {});
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const check = async (key: string) => {
    setBusy(key);
    try {
      const value = (inputs[key] || "").trim();
      const r = await post<Row>("/api/cookie/check", value ? { [key]: value } : {});
      setResults(r);
      useUi.getState().toastOk("Cookie 检测完成");
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const save = async (key: string) => {
    const value = (inputs[key] || "").trim();
    if (!value) {
      useUi.getState().toastWarn("先粘贴新的 Cookie 再保存");
      return;
    }
    setBusy(`save-${key}`);
    try {
      await post("/api/config", { cookies: { [key]: value } });
      setInputs((x) => ({ ...x, [key]: "" }));
      useUi.getState().toastOk("Cookie 已保存");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const clear = async (key: string) => {
    if (!window.confirm("清除这个平台已保存的 Cookie？清除后需要重新粘贴才能检索。")) return;
    setBusy(`clear-${key}`);
    try {
      await post("/api/config", { cookies: { clear: [key] } });
      useUi.getState().toastOk("已清除");
      await load();
    } catch (e) {
      useUi.getState().toastErr((e as Error).message);
    } finally {
      setBusy("");
    }
  };

  const flags = (saved.set as Row) || {};
  const lens = (saved.len as Row) || {};

  return (
    <>
      {list.map((item) => {
        const key = s(item.cookie_key);
        const isSaved = !!flags[key];
        const health = ((results[key] as unknown) || {}) as Row;
        // /api/cookie/check 的返回键是平台名，这里同时按平台名找一次，兼容两套键。
        const byName = results[s(item.name)] as Row | undefined;
        const h = (byName || health) as Row;
        return (
          <div className="cookie-row" key={key}>
            <div className="row-inline wrap">
              <b>{trText(s(item.label) || s(item.name))}</b>{" "}
              <span className="badge badge-muted">{isSaved ? t("ui.settings_net_panels.saved_chars", { n: Number(lens[key]) || 0 }) : t("ui.settings_net_panels.not_saved")}</span>
              {h?.state ? <span className={`badge ${s(h.state) === "ok" ? "badge-ok" : "badge-warn"}`}>{trText(s(h.message) || s(h.state))}</span> : null}
            </div>
            <Field label={`${trText(s(item.label) || s(item.name))} Cookie`} hint={s(item.cookie_hint) ? trText(s(item.cookie_hint)) : t("ui.settings_net_panels.paste_full_cookie_copied_from")}>
              <div className="row-inline wrap">
                <input
                  className="input mono"
                  placeholder={t(isSaved ? "ui.common.saved_blank_keeps_existing" : "ui.settings_net_panels.paste_cookie")}
                  value={inputs[key] || ""}
                  disabled={viewer}
                  onChange={(e) => setInputs((x) => ({ ...x, [key]: e.target.value }))}
                />
                <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void check(key)}>
                  {t("ui.settings_net_panels.check")}</button>
                <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void save(key)}>
                  {t("ui.settings_net_panels.save")}</button>
                <button className="btn ghost" disabled={!!busy || !isSaved} hidden={viewer} onClick={() => void clear(key)}>
                  {t("ui.settings_net_panels.clear")}</button>
              </div>
            </Field>
          </div>
        );
      })}
      {!list.length ? <p className="muted">{t("ui.settings_net_panels.loading_platform_list")}</p> : null}
      <p className="muted">{t("ui.settings_net_panels.checks_send_one_lightweight_request")}</p>
    </>
  );
}
