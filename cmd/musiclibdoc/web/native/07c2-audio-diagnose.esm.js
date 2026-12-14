/* 原生 ES module 构建产物（源：web-src/07c2-audio-diagnose.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export ui: reportAudioError
 * @import core: toast
 * @import i18n: tr, trApi
 * @import net: api
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
const { tr, trApi } = MLD.i18n;import { toast } from "./01-core.esm.js";

/* 试听加载失败时，除了浏览器的 error 事件，还要区分「文件不在」与「无权限」：
   1) 带 Range 的 GET 拿后端错误 JSON（HEAD 没有 body，只能看到 HTTP 404）；
   2) 拉 /api/diag/audio 把 stat / ACL / uid / mode 一起摊开。
   失败路径本身不再抛错：诊断接口失败时只显示主提示。 */
export async function reportAudioError(audio, trackId) {
  if (!audio.isConnected) return;
  let detail = "";
  try {
    // 用带 Range 的 GET 而非 HEAD：后端错误 JSON 写在 body 里，HEAD 没有 body，
    // 之前只显示「HTTP 404」看不到「音频文件不存在：xxx」这类确切原因。
    // Range 只取首字节，命中音频时也不会下载整首歌。
    const res = await fetch(audio.currentSrc || audio.src, { headers: { Range: "bytes=0-0" } });
    if (!res.ok) {
      let d = {};
      try { d = await res.json(); } catch (e) { /* 非 JSON 响应 */ }
      detail = trApi(d) || ("HTTP " + res.status);
    }
  } catch (e) { detail = tr("连不上音频服务"); }
  // 同时拉诊断接口，把 stat/ACL/权限错误码一起显示，直接区分「文件不在」和「无权限」。
  let diag = "";
  try {
    const dr = await MLD.net.api("/api/diag/audio?track=" + encodeURIComponent(trackId));
    const bits = [];
    if (dr.stat_error) bits.push(tr("stat失败:{error}", { error: dr.stat_error }));
    if (dr.stat_ok) bits.push(tr("stat成功 size={size}", { size: dr.size }));
    if (dr.safe_inside === false) bits.push(tr("不在音乐目录"));
    if (dr.acl_allows === false) bits.push(tr("用户ACL拒绝"));
    // stat 能过但 open 报 permission denied 时，几乎都是应用账号（musiclibdoc）
    // 不是文件属主、且文件没有 others/group 读权限。把两边 uid 和权限位带出来，
    // 一眼就能判断该去飞牛授权还是改文件权限。
    if (dr.process_uid >= 0) bits.push(tr("进程uid={uid}:{gid}", { uid: dr.process_uid, gid: dr.process_gid }));
    if (dr.file_uid >= 0) bits.push(tr("文件uid={uid}:{gid} mode={mode}", { uid: dr.file_uid, gid: dr.file_gid, mode: dr.file_mode || "-" }));
    if (dr.open_error) bits.push(tr("open失败:{error}", { error: dr.open_error }));
    if (dr.step) bits.push(tr("阶段:{step}", { step: dr.step }));
    if (dr.name) bits.push(tr("文件:{name}", { name: dr.name }));
    diag = bits.join("; ");
  } catch (e) { /* 诊断失败不影响主提示 */ }
  toast(tr("试听加载失败：{detail}{diag}", {
    detail: detail || tr("浏览器无法解码该音频，或应用账号读不到文件"),
    diag: diag ? tr("\n诊断：{diag}", { diag }) : "",
  }), "err");
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.ui = MLD.ui || {};
Object.assign(MLD.ui, { reportAudioError });
