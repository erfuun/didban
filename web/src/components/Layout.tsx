import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { api, clearMe } from "../api/client";
import { overviewQuery } from "../api/queries";
import { copy } from "../copy";
import { type HostLevel, dataIsOld, hostLevel } from "../hostStatus";
import { queryClient } from "../queryClient";
import { type Theme, applyTheme, initialTheme, saveTheme } from "../theme";

const levelText: Record<HostLevel, string> = {
  ok: copy.hosts.ok,
  stale: copy.hosts.stale,
  down: copy.hosts.down,
};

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

/** A clock that ticks so staleness is re-evaluated even when no new data arrives. */
function useNow(everyMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return now;
}

function HostIndicator() {
  const q = useQuery(overviewQuery);
  const now = useNow(5000);
  // A failed refresh keeps the last data around; it must not be shown as healthy.
  if (q.isError) {
    return (
      <div className="hosts" role="status" aria-label={copy.hosts.groupLabel}>
        <span className="chip chip-down" title={copy.hosts.hubUnreachableHint}>
          <span className="dot" aria-hidden="true" />
          {copy.hosts.hubUnreachable}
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
            className={`chip chip-${level}`}
          >
            <span className="dot" aria-hidden="true" />
            <bdi className="mono">{h.name}</bdi>
            {level !== "ok" && (
              <span className="chip-note">{levelText[level]}</span>
            )}
            {level === "ok" && <span className="sr-only">{levelText.ok}</span>}
          </Link>
        );
      })}
    </div>
  );
}

export function Layout() {
  const [theme, setTheme] = useState<Theme>(initialTheme);
  useSearchShortcut();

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

  return (
    <div className="shell">
      <a className="skip" href="#main">
        {copy.layout.skipToContent}
      </a>
      <header className="topbar">
        <Link to="/" className="brand">
          {copy.appName}
        </Link>
        <nav aria-label={copy.nav.label} className="nav">
          <Link
            to="/"
            activeOptions={{ exact: true }}
            activeProps={{ className: "active" }}
          >
            {copy.nav.overview}
          </Link>
          <Link to="/logs" activeProps={{ className: "active" }}>
            {copy.nav.logs}
          </Link>
          <Link to="/errors" activeProps={{ className: "active" }}>
            {copy.nav.errors}
          </Link>
        </nav>
        <HostIndicator />
        <div className="spacer" />
        <button type="button" className="btn btn-quiet" onClick={toggleTheme}>
          {theme === "dark"
            ? copy.layout.themeToLight
            : copy.layout.themeToDark}
        </button>
        <button type="button" className="btn btn-quiet" onClick={signOut}>
          {copy.layout.signOut}
        </button>
      </header>
      <main id="main" className="page" tabIndex={-1}>
        <Outlet />
      </main>
    </div>
  );
}
