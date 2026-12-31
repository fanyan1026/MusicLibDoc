/** 账号与通知：账号只读，改密/退出与通知测试都只在这一段里发生。 */
import { useRef, useState } from "react";
import { apiUrl, post } from "../../api/client";
import type { Config } from "../../api/types";
import { Check, Field } from "../../components";
import { t } from "../../i18n";
import { useAuth } from "../../stores/auth";
import { useUi } from "../../stores/ui";
import { asText, type Draft, type SectionProps } from "./model";

type Props = SectionProps & { cfg: Config | null };

export function SectionAccount({ draft, set, save, saving, viewer, cfg }: Props) {

  /** 本段的字段写入：段 id 在这里定死一次，避免每个 onChange 都重写一遍。 */
  const setd = <K extends keyof Draft>(key: K, value: Draft[K]) => set(key, value, "sec-account");
  const [currentPass, setCurrentPass] = useState("");
  const [password, setPassword] = useState("");
  const [notifyBusy, setNotifyBusy] = useState(false);
  const [passBusy, setPassBusy] = useState(false);
  const passBusyRef = useRef(false);

  /** 改密码必须带当前密码：后端比对新旧并校验身份，只发新密码必然 403。 */
  const changePassword = async () => {
    // 快速双击时 state 还没重渲染，必须用 ref 做同步防重入，避免并发两次 POST。
    if (passBusyRef.current) return;
    passBusyRef.current = true;
    setPassBusy(true);
    try {
      await post("/api/password", { password, current_password: currentPass });
      setPassword("");
      setCurrentPass("");
      // 非首次改密成功后后端会清空所有会话，当前页面已经失效；清理前端登录态并回登录页，
      // 避免用户继续停留在无法保存的界面反复报未登录。
      useAuth.setState({ role: "unknown", viewer: true, loaded: false });
      useUi.getState().toastOk(t("ui.settings_section_account.password_changed_relogin"));
      window.location.replace(apiUrl("/login.html"));
      return;
    } catch (e) {
      useUi.getState().toastErr(t("ui.settings_section_account.change_password_failed", { detail: (e as Error).message }));
    } finally {
      passBusyRef.current = false;
      setPassBusy(false);
    }
  };

  const logout = async () => {
    if (!window.confirm(t("ui.settings_section_account.sign_out_you_will_need"))) return;
    try {
      await post("/api/logout", {});
    } catch {
      /* 退出接口失败也照样跳登录页，服务端会话可能已失效 */
    }
    // 登录页在应用根下，反代挂在子路径时写死 "/login.html" 会跳到宿主根目录、直接 404。
    window.location.replace(apiUrl("/login.html"));
  };

  const testNotify = async () => {
    setNotifyBusy(true);
    try {
      const r = await post<Record<string, unknown>>("/api/notify/test", {});
      useUi.getState().toastOk(asText(r.message) || t("ui.settings_section_account.test_notification_sent"));
    } catch (e) {
      useUi.getState().toastErr(t("ui.settings_section_account.test_notification_failed", { detail: (e as Error).message }));
    } finally {
      setNotifyBusy(false);
    }
  };

  return (
    <section id="sec-account" className="card-sec">
      <h3 className="section-title">{t("ui.settings_section_account.account_notifications")}</h3>
      <div className="grid-2">
        <Field label={t("ui.settings_section_account.sign_in_username")}>
          <input className="input" value={draft.login_username} readOnly />
        </Field>
        <Field label={t("ui.settings_section_account.current_listen_port")} hint={t("ui.settings_section_account.port_this_process_is_actually")}>
          <input className="input" value={cfg?.listen_port ? String(cfg.listen_port) : "—"} readOnly />
        </Field>
      </div>
      {cfg?.listen_port_restart_required ? (
        <p className="muted">
          {t("ui.settings_section_account.saved_new_port_still_listening", {
            saved: cfg.listen_port_saved || cfg.listen_port || "—",
            running: cfg.listen_port || "—",
          })}
        </p>
      ) : null}
      <Field label={t("ui.settings_section_account.change_password")} hint={t("ui.settings_section_account.current_password_is_required_changing")}>
        <div className="row-inline wrap">
          <input className="input" type="password" placeholder={t("ui.common.current_password")} value={currentPass} onChange={(e) => setCurrentPass(e.target.value)} />
          <input className="input" type="password" placeholder={t("ui.common.new_password_at_least_8")} value={password} onChange={(e) => setPassword(e.target.value)} />
          <button className="btn" disabled={!password || !currentPass || saving || passBusy} hidden={viewer} onClick={() => void changePassword()}>
            {t("ui.settings_section_account.change")}</button>
          <button className="btn ghost" hidden={viewer} onClick={() => void logout()}>
            {t("ui.settings_section_account.log_out")}</button>
        </div>
      </Field>
    
      <h4 className="sub-title">{t("ui.settings_section_account.email_notifications")}</h4>
      <Check checked={draft.notify_email} onChange={(v) => setd("notify_email", v)}>{t("ui.settings_section_account.enable_smtp_email_notifications")}</Check>
      {draft.notify_email ? (
        <>
          <div className="grid-2">
            <Field label={t("ui.settings_section_account.smtp_server")}>
              <input className="input mono" placeholder="smtp.qq.com" value={draft.email_host} onChange={(e) => setd("email_host", e.target.value)} />
            </Field>
            <Field label={t("ui.settings_section_account.port")}>
              <input type="number" className="input" min={1} max={65535} value={draft.email_port} onChange={(e) => setd("email_port", Number(e.target.value))} />
            </Field>
            <Field label={t("ui.common.account")}>
              <input className="input mono" value={draft.email_user} onChange={(e) => setd("email_user", e.target.value)} />
            </Field>
            <Field label={t("ui.settings_section_account.auth_code_password")} hint={t("ui.settings_section_account.write_only_field_blank_keeps")}>
              <input className="input mono" type="password" placeholder={t("ui.settings_section_account.blank_keeps_saved")} value={draft.email_pass} onChange={(e) => setd("email_pass", e.target.value)} />
            </Field>
            <Field label={t("ui.settings_section_account.sender")}>
              <input className="input mono" value={draft.email_from} onChange={(e) => setd("email_from", e.target.value)} />
            </Field>
            <Field label={t("ui.settings_section_account.recipients")} hint={t("ui.settings_section_account.separate_multiple_recipients_with_commas")}>
              <input className="input mono" value={draft.email_to} onChange={(e) => setd("email_to", e.target.value)} />
            </Field>
          </div>
          <Check checked={draft.email_tls} onChange={(v) => setd("email_tls", v)}>{t("ui.settings_section_account.use_tls_encrypted_connection")}</Check>
        </>
      ) : null}
    
      <h4 className="sub-title">{t("ui.settings_section_account.wecom_notifications")}</h4>
      <Check checked={draft.notify_wecom} onChange={(v) => setd("notify_wecom", v)}>{t("ui.settings_section_account.enable_wecom_bot")}</Check>
      {draft.notify_wecom ? (
        <Field label={t("ui.settings_section_account.webhook_url")} hint={t("ui.settings_section_account.write_only_field_blank_keeps_2")}>
          <input
            className="input mono"
            placeholder={cfg?.notify?.wecom_webhook_set ? t("ui.common.saved_blank_keeps_existing") : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…"}
            value={draft.wecom_webhook}
            onChange={(e) => setd("wecom_webhook", e.target.value)}
          />
        </Field>
      ) : null}
    
      <h4 className="sub-title">{t("ui.settings_section_account.notification_timing")}</h4>
      <div className="checks">
        <Check checked={draft.on_download} onChange={(v) => setd("on_download", v)}>{t("ui.settings_section_account.after_lyrics_download")}</Check>
        <Check checked={draft.on_auto} onChange={(v) => setd("on_auto", v)}>{t("ui.settings_section_account.after_automatic_processing")}</Check>
        <Check checked={draft.on_error} onChange={(v) => setd("on_error", v)}>{t("ui.settings_section_account.on_errors")}</Check>
        <Check checked={draft.on_ingest} onChange={(v) => setd("on_ingest", v)}>{t("ui.settings_section_account.when_new_files_are_added")}</Check>
      </div>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-account")}>
          {t("ui.settings_section_account.save_account_notifications")}</button>
        <button className="btn ghost" disabled={notifyBusy} hidden={viewer} onClick={() => void testNotify()}>
          {t("ui.settings_section_account.send_test_notification")}</button>
      </div>
      <p className="muted">{t("ui.settings_section_account.test_notifications_use_saved_configuration")}</p>
    </section>
  );
}
