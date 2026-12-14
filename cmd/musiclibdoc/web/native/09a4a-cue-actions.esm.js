/* 原生 ES module 构建产物（源：web-src/09a4a-cue-actions.esm.js）。勿手改。 */
import { MLD } from "./00-mld.js";
import "./00-state.esm.js";
import "./01-core.esm.js";
import "./09b-organize.esm.js";

/*
 * @export services: splitCue, tagCue
 * @import core: api
 * @import i18n: tr
 * @import organize: jobFailText
 * 本段源码是 ES module，构建时由 build_web.py 自动包回 IIFE。
 * @import cmd: run
 */

const { tr } = MLD.i18n;import { api } from "./01-core.esm.js";
import { jobFailText } from "./09b-organize.esm.js";

/* ---------------- CUE 执行：补标签改名、整轨分割与续切 ----------------
 * 两个动作都把任务交给顶部任务条跟随；失败/取消一律用 jobFailText，
 * 不再说「去入库」，避免引导用户整理一批没写好标签的文件。
 */
export async function tagCue(btn) {
  const cue = btn.getAttribute("data-cuetag");
  const row = btn.parentElement;
  const res = row ? row.querySelector(".org-res") : null;
  btn.disabled = true;
  btn.textContent = tr("处理中…");
  if (res) res.textContent = tr("正在按 cue 写标签并改名，进度看顶部任务条");
  try {
    const r = await api("/api/cue/tag", {
      method: "POST",
      body: JSON.stringify({ cue }),
    });
    if (res) res.textContent = tr("已开始，文件留在原目录，补完去点「预览整理」入库");
    MLD.cmd.run("jobs.watch", r.job, false, (j) => {
      // 失败/取消不再说「结束，去入库」：那会引导用户去整理一批没写好标签的文件。
      if (res) res.textContent = j.status === "done"
        ? tr("补标签 + 改名结束：去点「预览整理」按标签入库")
        : jobFailText(j, tr("补标签 + 改名"));
      MLD.cmd.run("services.scanCue");
    });
  } catch (e) {
    btn.disabled = false;
    btn.textContent = tr("补标签 + 改名");
    if (res) res.textContent = e.message || tr("处理失败");
  }
}

export async function splitCue(btn, resume) {
  const cue = btn.getAttribute("data-cuesplit");
  const audio = btn.getAttribute("data-cueaudio");
  const row = btn.parentElement;
  const input = row ? row.querySelector(".cue-out") : null;
  const res = row ? row.querySelector(".org-res") : null;
  const out = input ? input.value.trim() : "";
  btn.disabled = true;
  btn.textContent = resume ? tr("续切中…") : tr("分割中…");
  if (res) res.textContent = resume ? tr("正在续切，已存在的同名分轨会跳过") : tr("正在切分，进度看顶部任务条");
  try {
    const r = await api("/api/cue/split", {
      method: "POST",
      body: JSON.stringify({ cue, audio, out_dir: out, resume: !!resume }),
    });
    if (res) res.textContent = tr("已开始，切完会在待整理目录里出现分轨文件");
    MLD.cmd.run("jobs.watch", r.job, false, (j) => {
      // 上次切到一半中断时，输出目录里会留下同名分轨；切分任务会带
      // cue_target_exists 错误码结束，这里给一次「续切」机会。
      if (!resume && j.status === "error" && String(j.message_code || "") === "cue_target_exists") {
        if (res) res.textContent = tr("目录里已有上次切出的分轨");
        btn.disabled = false;
        btn.textContent = tr("分割");
        if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
          return splitCue(btn, true);
        }
        if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
        MLD.cmd.run("services.scanCue");
        return;
      }
      if (res) res.textContent = j.status === "done"
        ? tr("切分结束：去点「预览整理」按标签入库")
        : jobFailText(j, resume ? tr("续切") : tr("切分")) + tr("（残缺分轨可先清掉再重切）");
      MLD.cmd.run("services.scanCue");
    });
  } catch (e) {
    const msg = e && e.message ? e.message : "";
    // 同步预检失败时同样按错误码判断，不依赖中文文案。
    if (!resume && e && e.code === "cue_target_exists") {
      btn.disabled = false;
      btn.textContent = tr("分割");
      if (window.confirm(tr("目录里已有上次切出的分轨，是否续切？已存在的同名文件会跳过，只补没切完的。"))) {
        return splitCue(btn, true);
      }
      if (res) res.textContent = tr("已取消：目录里已有同名分轨（可用续切跳过它们）");
      return;
    }
    btn.disabled = false;
    btn.textContent = tr("分割");
    if (res) res.textContent = msg || tr("分割失败");
  }
}

/* 挂回 MLD 命名空间（原生形态由模块自己完成，拼接形态由 wrap_esm 代劳） */
MLD.services = MLD.services || {};
Object.assign(MLD.services, { splitCue, tagCue });
