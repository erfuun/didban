import type { ReactNode } from "react";

/** A titled surface that groups one part of a page. */
export function Panel({
  title,
  hint,
  actions,
  flush,
  children,
}: {
  title?: string;
  hint?: string;
  actions?: ReactNode;
  /** No inner padding, for tables that run edge to edge. */
  flush?: boolean;
  children: ReactNode;
}) {
  return (
    <section className="panel">
      {(title || actions) && (
        <header className="panel-head">
          <div>
            {title && <h2>{title}</h2>}
            {hint && <p className="muted">{hint}</p>}
          </div>
          {actions}
        </header>
      )}
      <div className={flush ? "panel-body panel-flush" : "panel-body"}>
        {children}
      </div>
    </section>
  );
}
