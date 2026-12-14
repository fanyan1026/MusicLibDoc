/* 原生 ES module 构建产物：全局容器。由 tools/build_web.py --native 生成，勿手改。 */
/* i18n.js 是普通脚本，先于模块执行，会把 MLD.i18n 挂上；这里只保证容器存在。 */
const MLD = (globalThis.MLD = globalThis.MLD || {});
export { MLD };
