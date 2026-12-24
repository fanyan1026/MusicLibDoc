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
import { t as __t } from "../../i18n";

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
          {__t(busy ? "体检中…" : "接口体检（每个源搜一首歌）")}
        </button>
        {data?.probe_note ? <span className="muted">{__t(s(data.probe_note))}</span> : null}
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
            const badge = state === "timeout" ? ["badge-warn", __t("超时，未取到")] : hits > 0 ? ["badge-ok", __t("搜到 {hits} 条", { hits }) + __t(lyric ? "· 歌词可取" : "· 歌词取不到")] : ["badge-bad", __t("搜不到")];
              return (
                <li key={k}>
                  <span>{__t(s(st.label) || k)}</span> <span className="mono muted">{k}</span>{" "}
                  <span className={`badge ${badge[0]}`}>{__t(badge[1])}</span>
                </li>
              );
            })}
          </ul>
          <p className="muted">{__t("5 个歌词源都会真去检索一首样本歌；酷狗、酷我和 LRCLIB 不依赖 Cookie。")}</p>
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
          {__t(busy ? "诊断中…" : "开始网络诊断")}
        </button>
        {data ? <span className="muted">{__t(s(data.verdict))}</span> : null}
      </div>
      {rows.length ? (
        <ul className="mini-list">
          {rows.map((r, i) => {
            const tcp = (r.tcp4 as Row) || {};
            const ok = !!tcp.ok;
            return (
              <li key={`${s(r.host)}-${i}`}>
                <span className="mono">{s(r.host)}</span>{" "}
                <span className={`badge ${ok ? "badge-ok" : "badge-bad"}`}>{__t(ok ? `通 ${Number(tcp.ms) || 0} ms` : "不通")}</span>
                {!ok && tcp.err ? <span className="muted"> {__t(s(tcp.err))}</span> : null}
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
              <b>{__t(s(item.label) || s(item.name))}</b>{" "}
              <span className="badge badge-muted">{__t(isSaved ? `已保存 ${Number(lens[key]) || 0} 字符` : "未保存")}</span>
              {h?.state ? <span className={`badge ${s(h.state) === "ok" ? "badge-ok" : "badge-warn"}`}>{__t(s(h.message) || s(h.state))}</span> : null}
            </div>
            <Field label={`${__t(s(item.label) || s(item.name))} Cookie`} hint={s(item.cookie_hint) || __t("粘贴浏览器里复制的整段 Cookie；留空表示沿用已保存的")}>
              <div className="row-inline wrap">
                <input
                  className="input mono"
                  placeholder={__t(isSaved ? "已保存（留空沿用）" : "粘贴 Cookie")}
                  value={inputs[key] || ""}
                  disabled={viewer}
                  onChange={(e) => setInputs((x) => ({ ...x, [key]: e.target.value }))}
                />
                <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void check(key)}>
                  {__t("检测")}</button>
                <button className="btn ghost" disabled={!!busy} hidden={viewer} onClick={() => void save(key)}>
                  {__t("保存")}</button>
                <button className="btn ghost" disabled={!!busy || !isSaved} hidden={viewer} onClick={() => void clear(key)}>
                  {__t("清除")}</button>
              </div>
            </Field>
          </div>
        );
      })}
      {!list.length ? <p className="muted">{__t("正在读取平台清单…")}</p> : null}
      <p className="muted">{__t("检测只做一次轻量请求，不会写入；保存才写进 config.json，页面永远不回显明文。")}</p>
    </>
  );
}
