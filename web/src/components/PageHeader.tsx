import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect } from "react";
import { copy } from "../copy";

/** Breadcrumb trail, title with an optional status, and a slot for page actions. */
export function PageHeader({
  crumbs,
  title,
  status,
  subtitle,
  actions,
  docTitle,
}: {
  crumbs?: ReactNode;
  title: ReactNode;
  status?: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  /** The tab title when `title` is not plain text. */
  docTitle?: string;
}) {
  const tab = typeof title === "string" ? title : docTitle;
  useEffect(() => {
    if (tab) document.title = copy.dashboard.pageTitle(tab);
  }, [tab]);
  return (
    <header className="page-head">
      {crumbs && <div className="crumbs">{crumbs}</div>}
      <div className="page-head-row">
        <div className="page-head-main">
          <h1>{title}</h1>
          {status}
        </div>
        {actions && <div className="page-head-actions">{actions}</div>}
      </div>
      {subtitle && <p className="muted page-sub">{subtitle}</p>}
    </header>
  );
}

/** Routes in a breadcrumb go through the router, so the page does not reload. */
export function CrumbLink({
  to,
  children,
}: {
  to: "/" | "/errors";
  children: ReactNode;
}) {
  return <Link to={to}>{children}</Link>;
}
