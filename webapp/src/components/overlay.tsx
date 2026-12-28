/** 浮层与操作条：弹窗（带 Esc 栈）、更多菜单、内联操作条。 */
import { ReactNode, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { t, trText } from "../i18n";

// 弹窗栈：嵌套弹窗（专辑详情里再开标签/歌词/频谱）按一次 Esc 只关最上层。
const modalStack: symbol[] = [];

function modalFocusables(root: HTMLElement): HTMLElement[] {
  return Array.from(
    root.querySelectorAll<HTMLElement>(
      'button:not([disabled]):not([hidden]), [href], input:not([disabled]):not([hidden]), select:not([disabled]):not([hidden]), textarea:not([disabled]):not([hidden]), [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((el) => !el.closest("[hidden]") && el.getAttribute("aria-hidden") !== "true");
}

export function Modal({
  title,
  subtitle,
  onClose,
  children,
  footer,
}: {
  title: string;
  subtitle?: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
}) {
  const tokenRef = useRef<symbol>(Symbol("modal"));
  const modalRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const descId = useId();
  useEffect(() => {
    const token = tokenRef.current;
    modalStack.push(token);
    return () => {
      const i = modalStack.lastIndexOf(token);
      if (i >= 0) modalStack.splice(i, 1);
    };
  }, []);
  // 打开时把焦点移进弹窗（优先第一个可聚焦控件），卸载时还给触发元素。
  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const root = modalRef.current;
    if (root) {
      const first = modalFocusables(root)[0];
      (first || root).focus();
    }
    return () => {
      if (previous && document.contains(previous)) previous.focus();
    };
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const token = tokenRef.current;
      if (modalStack[modalStack.length - 1] !== token) return;
      if (e.key === "Escape") {
        e.stopImmediatePropagation();
        onClose();
        return;
      }
      if (e.key !== "Tab") return;
      const root = modalRef.current;
      if (!root) return;
      const items = modalFocusables(root);
      if (!items.length) {
        e.preventDefault();
        root.focus();
        return;
      }
      const active = document.activeElement as HTMLElement | null;
      if (!active || !root.contains(active)) {
        e.preventDefault();
        (e.shiftKey ? items[items.length - 1] : items[0]).focus();
      } else if (e.shiftKey && active === items[0]) {
        e.preventDefault();
        items[items.length - 1].focus();
      } else if (!e.shiftKey && active === items[items.length - 1]) {
        e.preventDefault();
        items[0].focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);
  // 弹窗统一 portal 到 body：内层弹窗（频谱/歌词/候选）嵌在外层弹窗里时，
  // 外层 modal 的 backdrop-filter 会成为 fixed 子元素的包含块，把内层裁掉。
  return createPortal(
    <div className="modal-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div
        ref={modalRef}
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={subtitle ? descId : undefined}
        tabIndex={-1}
      >
        <header className="modal-head">
          <div>
            <h2 id={titleId}>{title}</h2>
            {subtitle ? (
              <p id={descId} className="muted">
                {subtitle}
              </p>
            ) : null}
          </div>
          <button className="btn tiny" onClick={onClose}>
            {t("ui.common.close")}</button>
        </header>
        <div className="modal-body">{children}</div>
        {footer ? <footer className="modal-foot">{footer}</footer> : null}
      </div>
    </div>,
    document.body,
  );
}

export type MenuItem = {
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  hint?: string;
  /** 危险动作（写盘 / 覆盖）用红字，和普通动作区分开。 */
  danger?: boolean;
};

/**
 * 曲目动作条：动作平铺成可见按钮，标签保持完整语义，说明放 title，长标签也能找到完整动作。
 */
export function ActionStrip({ items, align = "end" }: { items: MenuItem[]; align?: "start" | "end" }) {
  return (
    <div className={`act-strip${align === "start" ? " act-strip-start" : ""}`}>
      {items.map((it, i) => (
        <button
          key={`${i}-${it.label}`}
          className={`btn tiny${it.danger ? " ghost" : ""}`}
          disabled={it.disabled}
          title={trText(it.hint)}
          onClick={() => it.onSelect()}
        >
          {trText(it.label)}
        </button>
      ))}
    </div>
  );
}

/**
 * 「更多」下拉菜单：按钮就地起菜单，面板 portal 到 body 用 fixed 定位。
 *
 * 表格（.table）带 overflow:hidden，直接放在单元格里的浮层会被裁掉，
 * 所以这里量一次按钮位置再画到 body 上，并夹进视口内。
 */
export function MoreMenu({ items, label = "更多" }: { items: MenuItem[]; label?: string }) {
  const anchor = useRef<HTMLButtonElement | null>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  const open = !!pos;
  const usable = items.filter((i) => !i.disabled || i.hint);

  const place = () => {
    const el = anchor.current;
    if (!el) return;
    const r = el.getBoundingClientRect();
    const w = 196;
    const h = Math.min(items.length * 34 + 12, 420);
    const left = Math.min(Math.max(8, r.right - w), window.innerWidth - w - 8);
    const below = r.bottom + 6;
    const top = below + h > window.innerHeight - 8 ? Math.max(8, r.top - h - 6) : below;
    setPos({ top, left });
  };

  useEffect(() => {
    if (!open) return;
    const close = () => setPos(null);
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node | null;
      if (anchor.current?.contains(t)) return;
      if (t && (t as HTMLElement).closest?.(".menu")) return;
      setPos(null);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setPos(null);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [open]);

  if (!usable.length) return null;

  return (
    <>
      <button
        ref={anchor}
        className="btn tiny ghost"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => (open ? setPos(null) : place())}
      >
        {trText(label)}
      </button>
      {pos
        ? createPortal(
            <div className="menu" role="menu" style={{ top: pos.top, left: pos.left }}>
              {items.map((it, i) => (
                <button
                  key={`${i}-${it.label}`}
                  role="menuitem"
                  className={`menu-item ${it.danger ? "danger" : ""}`}
                  disabled={it.disabled}
                  title={trText(it.hint)}
                  onClick={() => {
                    setPos(null);
                    it.onSelect();
                  }}
                >
                  {trText(it.label)}
                </button>
              ))}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}

/** 封面：没有内嵌封面时 /api/cover 会 404，这里统一退回占位符，避免一片破图。 */
