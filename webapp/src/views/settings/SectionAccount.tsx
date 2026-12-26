/** 账号与通知：账号只读，改密/退出与通知测试都只在这一段里发生。 */
import { useRef, useState } from "react";
import { apiUrl, post } from "../../api/client";
import type { Config } from "../../api/types";
import { Check, Field } from "../../components";
import { t as __t } from "../../i18n";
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
      useUi.getState().toastOk("密码已修改，请重新登录");
      window.location.replace(apiUrl("/login.html"));
      return;
    } catch (e) {
      useUi.getState().toastErr(`改密码失败：${(e as Error).message}`);
    } finally {
      passBusyRef.current = false;
      setPassBusy(false);
    }
  };

  const logout = async () => {
    if (!window.confirm(__t("退出登录？退出后需要重新输入账号密码。"))) return;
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
      useUi.getState().toastOk(asText(r.message) || "测试通知已发送");
    } catch (e) {
      useUi.getState().toastErr(`测试通知失败：${(e as Error).message}`);
    } finally {
      setNotifyBusy(false);
    }
  };

  return (
    <section id="sec-account" className="card-sec">
      <h3 className="section-title">{__t("账号与通知")}</h3>
      <div className="grid-2">
        <Field label={__t("登录用户名")}>
          <input className="input" value={draft.login_username} readOnly />
        </Field>
        <Field label={__t("当前监听端口")} hint={__t("当前进程实际监听的端口；端口由首次设置或部署层 port 文件决定，修改后需重启应用才会切换。")}>
          <input className="input" value={cfg?.listen_port ? String(cfg.listen_port) : "—"} readOnly />
        </Field>
      </div>
      {cfg?.listen_port_restart_required ? (
        <p className="muted">
          {__t("已保存新端口 {saved}，当前仍监听 {running}，重启乐库医生后生效。", {
            saved: cfg.listen_port_saved || cfg.listen_port || "—",
            running: cfg.listen_port || "—",
          })}
        </p>
      ) : null}
      <Field label={__t("改密码")} hint={__t("必须填当前密码做校验；改完当前会话会失效，需要重新登录。")}>
        <div className="row-inline wrap">
          <input className="input" type="password" placeholder={__t("当前密码")} value={currentPass} onChange={(e) => setCurrentPass(e.target.value)} />
          <input className="input" type="password" placeholder={__t("新密码（至少 8 位）")} value={password} onChange={(e) => setPassword(e.target.value)} />
          <button className="btn" disabled={!password || !currentPass || saving || passBusy} hidden={viewer} onClick={() => void changePassword()}>
            {__t("修改")}</button>
          <button className="btn ghost" hidden={viewer} onClick={() => void logout()}>
            {__t("退出登录")}</button>
        </div>
      </Field>
    
      <h4 className="sub-title">{__t("邮件通知")}</h4>
      <Check checked={draft.notify_email} onChange={(v) => setd("notify_email", v)}>{__t("启用 SMTP 邮件通知")}</Check>
      {draft.notify_email ? (
        <>
          <div className="grid-2">
            <Field label={__t("SMTP 服务器")}>
              <input className="input mono" placeholder="smtp.qq.com" value={draft.email_host} onChange={(e) => setd("email_host", e.target.value)} />
            </Field>
            <Field label={__t("端口")}>
              <input type="number" className="input" min={1} max={65535} value={draft.email_port} onChange={(e) => setd("email_port", Number(e.target.value))} />
            </Field>
            <Field label={__t("账号")}>
              <input className="input mono" value={draft.email_user} onChange={(e) => setd("email_user", e.target.value)} />
            </Field>
            <Field label={__t("授权码 / 密码")} hint={__t("只写字段：留空表示沿用已保存的，不回显。")}>
              <input className="input mono" type="password" placeholder={__t("留空沿用已保存")} value={draft.email_pass} onChange={(e) => setd("email_pass", e.target.value)} />
            </Field>
            <Field label={__t("发件人")}>
              <input className="input mono" value={draft.email_from} onChange={(e) => setd("email_from", e.target.value)} />
            </Field>
            <Field label={__t("收件人")} hint={__t("多个收件人用逗号分隔。")}>
              <input className="input mono" value={draft.email_to} onChange={(e) => setd("email_to", e.target.value)} />
            </Field>
          </div>
          <Check checked={draft.email_tls} onChange={(v) => setd("email_tls", v)}>{__t("使用 TLS 加密连接")}</Check>
        </>
      ) : null}
    
      <h4 className="sub-title">{__t("企业微信通知")}</h4>
      <Check checked={draft.notify_wecom} onChange={(v) => setd("notify_wecom", v)}>{__t("启用企业微信机器人")}</Check>
      {draft.notify_wecom ? (
        <Field label={__t("Webhook 地址")} hint={__t("只写字段：留空沿用已保存的；粘贴新地址才覆盖。")}>
          <input
            className="input mono"
            placeholder={__t(cfg?.notify?.wecom_webhook_set ? "已保存（留空沿用）" : "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…")}
            value={draft.wecom_webhook}
            onChange={(e) => setd("wecom_webhook", e.target.value)}
          />
        </Field>
      ) : null}
    
      <h4 className="sub-title">{__t("通知时机")}</h4>
      <div className="checks">
        <Check checked={draft.on_download} onChange={(v) => setd("on_download", v)}>{__t("下载歌词结束")}</Check>
        <Check checked={draft.on_auto} onChange={(v) => setd("on_auto", v)}>{__t("自动处理结束")}</Check>
        <Check checked={draft.on_error} onChange={(v) => setd("on_error", v)}>{__t("出现错误时")}</Check>
        <Check checked={draft.on_ingest} onChange={(v) => setd("on_ingest", v)}>{__t("有新文件入库")}</Check>
      </div>
      <div className="pane-actions">
        <button className="btn primary" disabled={saving} hidden={viewer} onClick={() => void save("sec-account")}>
          {__t("保存账号与通知")}</button>
        <button className="btn ghost" disabled={notifyBusy} hidden={viewer} onClick={() => void testNotify()}>
          {__t("发送测试通知")}</button>
      </div>
      <p className="muted">{__t("测试通知按当前已保存的配置发；改完字段要先保存再测。")}</p>
    </section>
  );
}
