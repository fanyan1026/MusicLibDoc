/* 事件绑定编排：按原顺序调用三个域模块，不在这里写具体事件。
 * 通过 MLD.init.register 注册，99-boot.js 统一执行。
 * @import events: jobs, main, settings
 * @import init: register
 * @sideeffect 本段唯一职责就是把 bindEvents 登记进初始化钩子
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 */

import { main } from "./10b1-events-main.esm.js";
import { settings } from "./10b2-events-settings.esm.js";
import { jobs } from "./10b3-events-jobs.esm.js";

function bindEvents() {
  main();
  settings();
  jobs();
}

MLD.init.register(bindEvents);
