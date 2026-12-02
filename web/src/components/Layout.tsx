import { useQuery } from "@tanstack/react-query";
import {
  Link,
  Outlet,
  useNavigate,
  useRouterState,
} from "@tanstack/react-router";
import {
  Badge,
  Button,
  IconButton,
  Sidebar,
  SidebarHeader,
  SidebarItem,
} from "@sakaniui/react";
import {
  IconBug,
  IconLayoutDashboard,
  IconLogout,
  IconMoon,
  IconSun,
  IconTerminal2,
} from "@sakaniui/react/icons";
import { useEffect, useState } from "react";
import { useNow } from "../hooks";
import { api, clearMe } from "../api/client";
import { overviewQuery } from "../api/queries";
import { copy } from "../copy";
import { DEFAULT_LOGS_SEARCH } from "../logsSearch";
import { dataIsOld, hostLevel, hostLevelText } from "../hostStatus";
import { queryClient } from "../queryClient";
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

const LEVEL_BADGE = {
  ok: "success",
  stale: "warning",
  down: "danger",
} as const;

function HostIndicator() {
  const q = useQuery(overviewQuery);
  const now = useNow(5000);
  // A failed refresh keeps the last data around; it must not be shown as healthy.
  if (q.isError) {
    return (
      <div className="hosts" role="status" aria-label={copy.hosts.groupLabel}>
        <span title={copy.hosts.hubUnreachableHint}>
          <Badge variant="danger">{copy.hosts.hubUnreachable}</Badge>
        </span>
      </div>
    );
  }
  if (!q.data) {
    return (
      <div className="hosts" role="status" aria-label={copy.hosts.groupLabel}>
        <span className="muted">{copy.hosts.loading}</span>
      </div>
    );
  }
  const old = dataIsOld(q.dataUpdatedAt, now);
  const hosts = q.data.hosts;
  const first = hosts[0];
  const notOk = hosts.filter((h) => hostLevel(h, old) !== "ok").length;
  return (
    <div
      className="hosts"
      role="status"
      aria-label={copy.hosts.groupLabel}
      title={notOk === 0 ? copy.hosts.allOk : copy.hosts.someNotOk(notOk)}
    >
      {first ? (
        <Link
          to="/hosts/$host"
          params={{ host: first.name }}
          className="hosts-label"
        >
          {copy.nav.hosts}
        </Link>
      ) : (
        <span className="hosts-label">{copy.nav.hosts}</span>
      )}
      {hosts.length === 0 && <span className="muted">{copy.hosts.none}</span>}
      {hosts.map((h) => {
        const level = hostLevel(h, old);
        return (
          <Link
            key={h.name}
            to="/hosts/$host"
            params={{ host: h.name }}
            className="host-link"
          >
            <Badge variant={LEVEL_BADGE[level]}>
              <bdi className="mono">{h.name}</bdi>
              {level !== "ok" && <> · {hostLevelText(level)}</>}
              {level === "ok" && (
                <span className="sr-only"> {hostLevelText("ok")}</span>
              )}
            </Badge>
          </Link>
        );
      })}
    </div>
  );
}

export function Layout() {
  const [theme, setTheme] = useState<Theme>(initialTheme);
  useSearchShortcut();
  const navigate = useNavigate();
  const path = useRouterState({ select: (r) => r.location.pathname });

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

  const onOverview =
    path === "/" || path.startsWith("/apps") || path.startsWith("/hosts");
  return (
    <div className="shell">
      <a className="skip" href="#main">
        {copy.layout.skipToContent}
      </a>
      <aside className="side">
        <Sidebar>
          <SidebarHeader type="brand" title={copy.appName} />
          {/* Buttons that navigate through the router: a plain href would reload the page. */}
          <SidebarItem
            icon={IconLayoutDashboard}
            label={copy.nav.overview}
            active={onOverview}
            onClick={() => void navigate({ to: "/" })}
          />
          <SidebarItem
            icon={IconTerminal2}
            label={copy.nav.logs}
            active={path.startsWith("/logs")}
            onClick={() =>
              void navigate({ to: "/logs", search: DEFAULT_LOGS_SEARCH })
            }
          />
          <SidebarItem
            icon={IconBug}
            label={copy.nav.errors}
            active={path.startsWith("/errors")}
            onClick={() => void navigate({ to: "/errors" })}
          />
        </Sidebar>
      </aside>
      <div className="content">
        <header className="topbar">
          <HostIndicator />
          <div className="spacer" />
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
          <Button
            variant="ghost"
            leftIcon={<IconLogout size={16} />}
            onClick={signOut}
          >
            {copy.layout.signOut}
          </Button>
        </header>
        <main id="main" className="page" tabIndex={-1}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
