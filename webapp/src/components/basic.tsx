/** 基础展示件：封面、表单字段、空态、徽章。 */
import { ReactNode, useEffect, useState } from "react";
import { mediaUrl } from "../api/client";

import { trText } from "../i18n";

export function AlbumCover({ src, alt, className }: { src?: string; alt?: string; className?: string }) {
  const [bad, setBad] = useState(false);
  // src 变化（例如用户改选了新封面）时要清掉上一张图的失败态，否则会一直停在 ♪。
  useEffect(() => {
    setBad(false);
  }, [src]);
  if (!src || bad) return <span className={`cover-placeholder ${className || ""}`}>♪</span>;
  const url = mediaUrl(src);
  // 封面前端只接受站内路径或 http(s)，拒绝 javascript: 等异常协议；外部图不带 Referer。
  if (!/^(?:\/|https?:\/\/)/i.test(url)) return <span className={`cover-placeholder ${className || ""}`}>♪</span>;
  return <img className={className} src={url} alt={alt || ""} loading="lazy" referrerPolicy="no-referrer" onError={() => setBad(true)} />;
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field-label">{trText(label)}</span>
      {children}
      {hint ? <span className="field-hint">{trText(hint)}</span> : null}
    </label>
  );
}

export function Empty({ title, hint, action }: { title: string; hint?: string; action?: ReactNode }) {
  return (
    <div className="empty">
      <p>{trText(title)}</p>
      {hint ? <p className="muted">{trText(hint)}</p> : null}
      {action}
    </div>
  );
}

export function Badge({ kind, children }: { kind: "ok" | "warn" | "bad" | "info" | "muted"; children: ReactNode }) {
  return <span className={`badge badge-${kind}`}>{children}</span>;
}

/** 勾选项：checked / onChange 直接收布尔的写法，省得每处都写一遍 e.target.checked。 */
export function Check({
  checked,
  onChange,
  disabled,
  children,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  children: ReactNode;
}) {
  return (
    <label className="check">
      <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      {children}</label>
  );
}
