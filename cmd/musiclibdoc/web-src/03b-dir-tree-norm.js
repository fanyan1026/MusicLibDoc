/*
 * @export tree: DIR_CASE_INSENSITIVE, coreNormPath, dirKey
 */
(function (MLD) {
/* 路径归一与比较口径：目录树构建/渲染、目录内取曲目、改标签弹窗共用。 */
function coreNormPath(p) {
  return String(p || "").replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/+$/, "");
}

/* 目录比较用的键。
   节点 path 保留原始大小写（要显示文件夹名），但比较必须用同一口径：
   NAS / Linux 的文件系统区分大小写，默认按真实字符串精确比较；
   Windows 文件系统本身不区分大小写，才统一转小写，否则同一目录的
   大小写差异会让右侧曲目列表变成 0 首。 */
const DIR_CASE_INSENSITIVE = (() => {
  const p = String((typeof navigator !== "undefined" && navigator.platform) || "");
  const ua = String((typeof navigator !== "undefined" && navigator.userAgent) || "");
  return /Win/i.test(p) || /Windows/i.test(ua);
})();

function dirKey(p) {
  const s = coreNormPath(p);
  return DIR_CASE_INSENSITIVE ? s.toLowerCase() : s;
}

MLD.tree = MLD.tree || {};
Object.assign(MLD.tree, { coreNormPath, dirKey, DIR_CASE_INSENSITIVE });
})(window.MLD = window.MLD || {});
