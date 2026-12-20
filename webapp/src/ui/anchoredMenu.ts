/**
 * 顶栏下拉菜单的落点计算（纯函数，便于单测）。
 *
 * 只做两件事：按锚点右对齐、并夹进视口；下方放不下就翻到锚点上方。
 * 之所以要自己算而不是交给 CSS：浮层挂在 body 上（顶栏的 backdrop-filter
 * 会把子元素裁在顶栏盒子里），所以没有可用的 CSS 定位上下文。
 */
type Rect = { top: number; bottom: number; left: number; right: number };
type Size = { w: number; h: number };
type Point = { top: number; left: number };

/** margin 为距视口边缘的最小留白；gap 为菜单与锚点之间的间距。 */
export function placeAnchoredMenu(
  anchor: Rect,
  size: Size,
  viewport: Size,
  margin = 8,
  gap = 6,
): Point {
  const maxLeft = Math.max(margin, viewport.w - size.w - margin);
  const left = Math.min(Math.max(margin, anchor.right - size.w), maxLeft);
  const below = anchor.bottom + gap;
  const above = anchor.top - size.h - gap;
  const fitsBelow = below + size.h <= viewport.h - margin;
  const top = fitsBelow || above < margin ? below : above;
  return { top, left };
}
