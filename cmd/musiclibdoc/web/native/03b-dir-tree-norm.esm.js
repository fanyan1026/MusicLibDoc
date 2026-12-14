/* 原生 ES module 构建产物（源：web-src/03b-dir-tree-norm.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";

/*
 * @export tree: DIR_CASE_INSENSITIVE, coreNormPath, dirKey
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */
/* 路径归一与比较口径：目录树构建/渲染、目录内取曲目、改标签弹窗共用。 */
export function coreNormPath(p) {
  return String(p || "").replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/+$/, "");
}

/* 目录比较用的键。
   节点 path 保留原始大小写（要显示文件夹名），但比较必须用同一口径：
   NAS / Linux 的文件系统区分大小写，默认按真实字符串精确比较；
   Windows 文件系统本身不区分大小写，才统一转小写，否则同一目录的
   大小写差异会让右侧曲目列表变成 0 首。 */
export const DIR_CASE_INSENSITIVE = (() => {
  const p = String((typeof navigator !== "undefined" && navigator.platform) || "");
  const ua = String((typeof navigator !== "undefined" && navigator.userAgent) || "");
  return /Win/i.test(p) || /Windows/i.test(ua);
})();

export function dirKey(p) {
  const s = coreNormPath(p);
  return DIR_CASE_INSENSITIVE ? s.toLowerCase() : s;
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { DIR_CASE_INSENSITIVE, coreNormPath, dirKey });
