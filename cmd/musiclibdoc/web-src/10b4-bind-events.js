/* 事件绑定编排：按原顺序调用三个域模块，不在这里写具体事件。
 * 通过 MLD.init.register 注册，99-boot.js 统一执行。
 * @import events: jobs, main, settings
 * @import init: register
 */
(function (MLD) {
  function bindEvents() {
    MLD.events.main();
    MLD.events.settings();
    MLD.events.jobs();
  }

  MLD.init.register(bindEvents);
})(window.MLD = window.MLD || {});
