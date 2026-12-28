/** 网络与 Cookie：代理是只写字段，留空表示保留旧值。 */
import { Check, Field } from "../../components";
import { t } from "../../i18n";
import type { Draft, SectionProps } from "./model";
import { CookiePanel, NetProbePanel, SourcesProbePanel } from "./NetPanels";

export function SectionNet({ draft, set, save, saving, viewer }: SectionProps) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-net");
  return (
    <section id="sec-net" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_net.network_cookies")}</h3>
      <div className="grid-2">
        <Field label={t("ui.settings_section_net.http_proxy")} hint={t("ui.settings_section_net.leave_blank_to_keep_saved")}>
          <textarea
            className="input mono"
            rows={2}
            value={draft.proxy}
            disabled={draft.proxy_clear}
            placeholder={draft.proxy_set && !draft.proxy_clear ? t("ui.settings_section_net.saved_leave_blank_to_keep") : undefined}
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
              {t("ui.settings_section_net.clear_saved_proxy")}
            </label>
          ) : null}
        </Field>
        <Field label={t("ui.settings_section_net.trusted_reverse_proxies")} hint={t("ui.settings_section_net.one_cidr_ip_per_line")}>
          <textarea className="input mono" rows={2} value={draft.trusted_proxies} onChange={(e) => setd("trusted_proxies", e.target.value)} />
        </Field>
        <Field label={t("ui.settings_section_net.gateway_admin_list")} hint={t("ui.settings_section_net.one_feiniu_user_id_or")}>
          <textarea className="input mono" rows={2} value={draft.gateway_admins} onChange={(e) => setd("gateway_admins", e.target.value)} />
        </Field>
      </div>
      <Check checked={draft.prefer_ipv4} onChange={(v) => setd("prefer_ipv4", v)}>{t("ui.settings_section_net.prefer_ipv4_reduces_waits_when")}</Check>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-net")}>
          {t("ui.settings_section_net.save_network_settings")}</button>
      </div>
      <h4 className="sub-title">{t("ui.settings_section_net.platform_endpoint_check")}</h4>
      <SourcesProbePanel />
      <h4 className="sub-title">{t("ui.settings_section_net.network_connectivity")}</h4>
      <NetProbePanel />
      <h4 className="sub-title">{t("ui.settings_section_net.platform_cookies")}</h4>
      <CookiePanel />
    </section>
  );
}
