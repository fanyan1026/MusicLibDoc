/* 原生 ES module 构建产物（源：web-src/09g2-settings-notify.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export settings: notifyFormBody, setWecomHookSaved, testNotifyChannel, validateNotifyConfig
 * @import core: api, esc
 * @import dom: $
 * @import i18n: tr, trApiItem
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
import { $ } from "./01-core.esm.js";
import { esc, api } from "./01-core.esm.js";
const { tr, trApiItem } = MLD.i18n;export function notifyFormBody() {
  return {
    email_enabled: $("#cfgNotifyEmail").checked,
    email_host: $("#cfgMailHost").value.trim(),
    email_port: Number($("#cfgMailPort").value) || 465,
    email_tls: $("#cfgMailTls").value !== "0",
    email_user: $("#cfgMailUser").value.trim(),
    // 授权码 / Webhook 是只写字段：GET 不回显，留空表示保留已保存的值。
    email_pass: $("#cfgMailPass").value,
    email_from: $("#cfgMailFrom").value.trim(),
    email_to: $("#cfgMailTo").value.trim(),
    wecom_enabled: $("#cfgNotifyWecom").checked,
    wecom_webhook: $("#cfgWecomHook").value.trim(),
    on_download: $("#cfgNotifyDownload").checked,
    on_auto: $("#cfgNotifyAuto").checked,
    on_error: $("#cfgNotifyError").checked,
    on_ingest: $("#cfgNotifyIngest").checked,
  };
}

// 企业微信 Webhook 是否已保存过。GET 不回显地址（只回 wecom_webhook_set），
// 打开设置时输入框始终为空，校验时用它区分「留空沿用」和「真的没填」。
let wecomHookSaved = false;
export function setWecomHookSaved(v) { wecomHookSaved = !!v; }

/* 通知配置的前端预校验：后端只在真正发送时 WARN，保存阶段会把
    “启用了但没填地址”的配置写进去，用户以为已经生效。这里在提交前挡住。 */
export function validateNotifyConfig(n) {
  if (!n) return "";
  if (n.wecom_enabled) {
    if (!n.wecom_webhook) {
      // Webhook 只写不读：打开设置时输入框为空，留空提交表示沿用已保存的值。
      if (!wecomHookSaved) return tr("企业微信通知已启用，请填写 Webhook 地址");
    } else {
      let u;
      try { u = new URL(n.wecom_webhook); } catch (e) { return tr("企业微信 Webhook 不是合法 URL"); }
      if (u.protocol !== "https:" || u.hostname !== "qyapi.weixin.qq.com" ||
          u.pathname !== "/cgi-bin/webhook/send" || !u.searchParams.get("key")) {
        return tr("企业微信 Webhook 必须是 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…");
      }
    }
  }
  if (n.email_enabled) {
    const emailRe = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
    if (!n.email_host) return tr("邮件通知已启用，请填写 SMTP 服务器地址");
    const from = n.email_from || n.email_user;
    if (!from) return tr("邮件通知已启用，请填写发件人邮箱");
    if (!emailRe.test(from)) return tr("发件人邮箱格式不正确：{email}", { email: from });
    if (!n.email_to) return tr("邮件通知已启用，请填写收件人邮箱");
    const bad = n.email_to.split(/[,;，；\s]+/).filter(Boolean).find(x => !emailRe.test(x));
    if (bad) return tr("收件人邮箱格式不正确：{email}", { email: bad });
  }
  return "";
}

export async function testNotifyChannel(channel) {  const isEmail = channel === "email";
  const btn = $(isEmail ? "#btnNotifyTestEmail" : "#btnNotifyTestWecom");
  const box = $(isEmail ? "#notifyTestEmailResult" : "#notifyTestWecomResult");
  const label = btn ? btn.textContent : "";
  if (btn) { btn.disabled = true; btn.textContent = tr("发送中…"); }
  if (box) box.innerHTML = `<span class="muted">${tr("正在用当前表单里的{channel}配置发送…", { channel: isEmail ? tr("邮件") : tr("企业微信") })}</span>`;
  try {
    // 只测当前通道，并且直接用页面上当前输入，不需要先保存。
    const r = await api("/api/notify/test", { method: "POST", body: JSON.stringify({ notify: notifyFormBody(), channel }) });
    const res = isEmail ? r.email : r.wecom;
    const code = String((isEmail ? r.email_code : r.wecom_code) || "");
    const params = (isEmail ? r.email_params : r.wecom_params) || {};
    const ok = code === "notify_sent";
    const text = code ? trApiItem({ error_code: code, error_params: params, error: res }) : (res ? tr(res) : tr("没有返回结果"));
    if (box) box.innerHTML = `<span${ok ? "" : ' style="color:var(--red)"'}>${esc(text)}</span>`;
  } catch (e) {
    if (box) box.innerHTML = `<span style="color:var(--red)">${esc(e.message || tr("发送失败"))}</span>`;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = label; }
  }
}

/* 通知配置：表单取值、前端预校验、分通道测试。 */

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.settings = MLD.settings || {};
Object.assign(MLD.settings, { notifyFormBody, setWecomHookSaved, testNotifyChannel, validateNotifyConfig });
