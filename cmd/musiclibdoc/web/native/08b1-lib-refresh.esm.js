/* 原生 ES module 构建产物（源：web-src/08b1-lib-refresh.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";

/*
 * @export jobs: scheduleLibRefresh

 * @import cmd: run
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

/* 任务收尾后的曲库刷新闸门：多个任务接连结束时只真正刷新一次。 */
// 收尾时的曲库刷新闸门：多个任务接连结束（扫描完紧接全自动、批量修复分批落库）
// 时，每个任务都拉一遍 /api/library + /api/tracks，会触发多次整库视图重建。
// 这里保证 1.5 秒内只真正刷一次；窗口内的请求合并成一次尾部刷新，最后那笔改动
// 不会被丢掉，只是晚一点可见。
let _libRefreshAt = 0;
let _libRefreshPending = null;
const LIB_REFRESH_GAP_MS = 1500;

export function scheduleLibRefresh() {
  const wait = LIB_REFRESH_GAP_MS - (Date.now() - _libRefreshAt);
  if (wait <= 0) {
    _libRefreshAt = Date.now();
    return MLD.cmd.run("settings.refreshData");
  }
  if (_libRefreshPending) return _libRefreshPending.promise;
  let resolveFn = null;
  const promise = new Promise(res => { resolveFn = res; });
  const timer = setTimeout(() => {
    _libRefreshPending = null;
    _libRefreshAt = Date.now();
    MLD.cmd.run("settings.refreshData").then(resolveFn, resolveFn);
  }, wait);
  _libRefreshPending = { promise, timer };
  return promise;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.jobs = MLD.jobs || {};
Object.assign(MLD.jobs, { scheduleLibRefresh });
