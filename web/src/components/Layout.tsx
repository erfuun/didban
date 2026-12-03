import { useQuery } from "@tanstack/react-query";
import {
  Link,
  Outlet,
  useNavigate,
  useRouterState,
} from "@tanstack/react-router";
import {
  Badge,
  IconButton,
  Sidebar,
  SidebarFooter,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarItem,
} from "@sakaniui/react";
import {
  IconBell,
  IconBug,
  IconGauge,
  IconPlayerPlay,
  IconDatabase,
  IconLayoutDashboard,
  IconLogout,
  IconMoon,
  IconServer,
  IconSettings,
  IconSun,
  IconTerminal2,
} from "@sakaniui/react/icons";
import { useEffect, useState } from "react";
import { useNow } from "../hooks";
import { api, clearMe, getMe } from "../api/client";
import {
  actionsQuery,
  alertsQuery,
  databaseQuery,
  overviewQuery,
} from "../api/queries";
import { attentionCount } from "../alerts";
import { copy } from "../copy";
import { Logo } from "./Logo";
import { relative } from "../format";
import { dataIsOld, hostLevel } from "../hostStatus";
import { DEFAULT_LOGS_SEARCH } from "../logsSearch";
import { queryClient } from "../queryClient";
import { problemsFor } from "../status";
import { type Theme, applyTheme, initialTheme, saveTheme } from "../theme";

function isTyping(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  return (
    el.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName)
  );
}

/** `/` jumps to the page's search box (marked data-search), as on most dashboards. */
function useSearchShortcut() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.key !== "/" ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        isTyping(e.target)
      )
        return;
      const box =
        document.querySelector<HTMLInputElement>("input[data-search]");
      if (!box) return;
      e.preventDefault();
      box.focus();
      box.select();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
}

/** One badge for the whole system, from the same overview poll the pages use. */
function SystemStatus() {
  const q = useQuery(overviewQuery);
  const now = useNow(5000);
  // A failed refresh keeps the last data around; it must not be shown as healthy.
  if (q.isError)
    return (
      <span title={copy.hosts.hubUnreachableHint}>
        <Badge variant="danger" emphasis="solid">
          {copy.hosts.hubUnreachable}
        </Badge>
      </span>
    );
  if (!q.data) return <span className="muted">{copy.hosts.loading}</span>;
  const old = dataIsOld(q.dataUpdatedAt, now);
  const p = problemsFor(q.data.apps, q.data.hosts, old);
  const issues = p.apps.length + p.hosts.length + p.checks.length;
  return (
    <Link to="/" role="status" aria-label={copy.hosts.groupLabel}>
      {issues === 0 ? (
        <Badge variant="success">{copy.dashboard.systemOk}</Badge>
      ) : (
        <Badge variant="danger">{copy.dashboard.systemIssues(issues)}</Badge>
      )}
    </Link>
  );
}

const COLLAPSE_KEY = "didban-sidebar";

function initialCollapsed(): boolean {
  try {
    const stored = localStorage.getItem(COLLAPSE_KEY);
    if (stored !== null) return stored === "1";
  } catch {
    // Fall through to the screen-size default.
  }
  // Narrow screens start as an icon rail so the content keeps the room.
  return globalThis.matchMedia?.("(max-width: 760px)").matches ?? false;
}

/** How fresh the data on screen is: a pulsing dot and the age of the last overview poll. */
function Freshness() {
  const q = useQuery(overviewQuery);
  const now = useNow(1000);
  if (!q.dataUpdatedAt) return null;
  const ago = relative(new Date(q.dataUpdatedAt).toISOString(), now);
  return (
    <span
      className="fresh muted"
      title={new Date(q.dataUpdatedAt).toLocaleString()}
    >
      <span className="pulse" aria-hidden="true" />
      {copy.dashboard.updated(ago ?? copy.format.justNow)}
    </span>
  );
}

export function Layout() {
  const [theme, setTheme] = useState<Theme>(initialTheme);
  const [collapsed, setCollapsed] = useState(initialCollapsed);
  const toggleSidebar = () =>
    setCollapsed((c) => {
      try {
        localStorage.setItem(COLLAPSE_KEY, c ? "0" : "1");
      } catch {
        // The choice then lasts only for this page view.
      }
      return !c;
    });
  useSearchShortcut();
  const navigate = useNavigate();
  const path = useRouterState({ select: (r) => r.location.pathname });
  const overview = useQuery(overviewQuery);
  const me = useQuery({ queryKey: ["me"], queryFn: getMe });
  const now = useNow(5000);
  const old = dataIsOld(overview.dataUpdatedAt, now);

  const toggleTheme = () => {
    const next: Theme = theme === "dark" ? "light" : "dark";
    applyTheme(next);
    saveTheme(next);
    setTheme(next);
  };

  const signOut = async () => {
    try {
      await api.logout();
    } catch {
      // The session may already be gone; either way we leave.
    }
    clearMe();
    queryClient.clear();
    globalThis.location.assign("/login");
  };

  const databases = useQuery(databaseQuery);
  const hasDatabase = (databases.data?.hosts.length ?? 0) > 0;
  const alerts = useQuery(alertsQuery);
  const actions = useQuery(actionsQuery);
  const firingCount = attentionCount(alerts.data?.firing ?? []);
  const onOverview = path === "/" || path.startsWith("/apps");
  return (
    <div className="shell">
      <a className="skip" href="#main">
        {copy.layout.skipToContent}
      </a>
      <aside className="side" aria-label={copy.nav.label}>
        <Sidebar collapsed={collapsed}>
          <SidebarHeader
            type="brand-toggle"
            title={copy.appName}
            logo={<Logo />}
            collapsed={collapsed}
            onToggle={toggleSidebar}
          />
          {!collapsed && (
            <SidebarGroupLabel>{copy.dashboard.monitor}</SidebarGroupLabel>
          )}
          {/* Buttons that navigate through the router: a plain href would reload the page. */}
          <SidebarItem
            icon={IconLayoutDashboard}
            collapsed={collapsed}
            label={copy.nav.overview}
            active={onOverview}
            onClick={() => void navigate({ to: "/" })}
          />
          <SidebarItem
            icon={IconTerminal2}
            collapsed={collapsed}
            label={copy.nav.logs}
            active={path.startsWith("/logs")}
            onClick={() =>
              void navigate({ to: "/logs", search: DEFAULT_LOGS_SEARCH })
            }
          />
          <SidebarItem
            icon={IconGauge}
            collapsed={collapsed}
            label={copy.nav.performance}
            active={path.startsWith("/performance")}
            onClick={() => void navigate({ to: "/performance" })}
          />
          {hasDatabase && (
            <SidebarItem
              icon={IconDatabase}
              collapsed={collapsed}
              label={copy.database.nav}
              active={path.startsWith("/database")}
              onClick={() => void navigate({ to: "/database" })}
            />
          )}
          <SidebarItem
            icon={IconBell}
            collapsed={collapsed}
            label={copy.nav.alerts}
            active={path.startsWith("/alerts")}
            badge={firingCount > 0 ? String(firingCount) : undefined}
            onClick={() => void navigate({ to: "/alerts" })}
          />
          {(actions.data?.hosts.length ?? 0) > 0 && (
            <SidebarItem
              icon={IconPlayerPlay}
              collapsed={collapsed}
              label={copy.nav.actions}
              active={path.startsWith("/actions")}
              onClick={() => void navigate({ to: "/actions" })}
            />
          )}
          <SidebarItem
            icon={IconBug}
            collapsed={collapsed}
            label={copy.nav.errors}
            active={path.startsWith("/errors")}
            onClick={() => void navigate({ to: "/errors" })}
          />
          {overview.data && overview.data.hosts.length > 0 && (
            <>
              {!collapsed && (
                <SidebarGroupLabel>
                  {copy.dashboard.hostsGroup}
                </SidebarGroupLabel>
              )}
              {overview.data.hosts.map((h) => (
                <SidebarItem
                  key={h.name}
                  icon={IconServer}
                  collapsed={collapsed}
                  label={h.name}
                  active={path === `/hosts/${encodeURIComponent(h.name)}`}
                  badge={hostLevel(h, old) === "ok" ? undefined : "!"}
                  onClick={() =>
                    void navigate({
                      to: "/hosts/$host",
                      params: { host: h.name },
                    })
                  }
                />
              ))}
            </>
          )}
          {!collapsed && (
            <SidebarGroupLabel>{copy.nav.manage}</SidebarGroupLabel>
          )}
          <SidebarItem
            icon={IconSettings}
            collapsed={collapsed}
            label={copy.nav.settings}
            active={path.startsWith("/settings")}
            onClick={() => void navigate({ to: "/settings" })}
          />
        </Sidebar>
        {collapsed ? (
          <div className="side-foot">
            <IconButton
              icon={IconLogout}
              variant="ghost"
              aria-label={copy.layout.signOut}
              onClick={signOut}
            />
          </div>
        ) : (
          <SidebarFooter
            type="actions"
            title={me.data?.username}
            onSignOut={signOut}
          />
        )}
      </aside>
      <div className="content">
        <header className="topbar">
          <SystemStatus />
          <div className="spacer" />
          <Freshness />
          <IconButton
            icon={theme === "dark" ? IconSun : IconMoon}
            variant="ghost"
            aria-label={
              theme === "dark"
                ? copy.layout.themeToLight
                : copy.layout.themeToDark
            }
            onClick={toggleTheme}
          />
        </header>
        <main id="main" className="page" tabIndex={-1}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
