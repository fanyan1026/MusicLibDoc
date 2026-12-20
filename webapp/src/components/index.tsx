/**
 * 通用组件出口：调用方统一 `from "../components"`，内部按职责分文件。
 *
 * - basic    封面 / 字段 / 空态 / 徽章
 * - overlay  弹窗 / 菜单 / 操作条
 * - feedback 提示条 / 任务条
 * - spectrum 频谱图与判定原因
 * - audition 试听核对
 * - hooks    取数钩子
 */
export { AlbumCover, Badge, Check, Empty, Field } from "./basic";
export { ActionStrip, Modal, MoreMenu } from "./overlay";
export type { MenuItem } from "./overlay";
export { JobBar, Toasts } from "./feedback";
export { SpectrumModal } from "./spectrum";
export { TrackAudition } from "./audition";
export { useAsync, useJob } from "./hooks";
