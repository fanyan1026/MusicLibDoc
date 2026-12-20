/** 网络与 Cookie：代理是只写字段，留空表示保留旧值。 */
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { CookiePanel, NetProbePanel, SourcesProbePanel } from "./NetPanels";

export function SectionNet({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-net");
  return (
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
              setd("proxy", v);
              if (v.trim()) setd("proxy_clear", false);
            }}
          />
          {draft.proxy_set ? (
            <label className="check">
              <input
                type="checkbox"
                checked={draft.proxy_clear}
                onChange={(e) => {
                  setd("proxy_clear", e.target.checked);
                  if (e.target.checked) setd("proxy", "");
                }}
              />
              {__t("清除已保存的代理")}
            </label>
          ) : null}
        </Field>
        <Field label={__t("可信反向代理")} hint={__t("每行一个 CIDR / IP；只有来自这些地址的 X-Forwarded-For 才认。")}>
          <textarea className="input mono" rows={2} value={draft.trusted_proxies} onChange={(e) => setd("trusted_proxies", e.target.value)} />
        </Field>
        <Field label={__t("网关管理员名单")} hint={__t("每行一个飞牛用户 id 或用户名；空表示只认 X-Trim-Isadmin。")}>
          <textarea className="input mono" rows={2} value={draft.gateway_admins} onChange={(e) => setd("gateway_admins", e.target.value)} />
        </Field>
      </div>
      <Check checked={draft.prefer_ipv4} onChange={(v) => setd("prefer_ipv4", v)}>{__t("优先使用 IPv4（IPv6 不通时减少等待）")}</Check>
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
  );
}
