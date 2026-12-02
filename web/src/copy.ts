import { ApiError } from "./api/client";

// Every user-visible string lives here, in English.

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** Spells a retry delay for people: seconds under a minute, otherwise whole minutes rounded up. */
export function retryIn(seconds: number): string {
  const s = Math.max(1, Math.ceil(seconds));
  return s < 60
    ? plural(s, "second", "seconds")
    : plural(Math.ceil(s / 60), "minute", "minutes");
}

export const copy = {
  appName: "Didban",
  format: {
    byteUnits: ["B", "KB", "MB", "GB", "TB"],
    days: "d",
    hours: "h",
    minutes: "m",
    seconds: "s",
    justNow: "just now",
    minAgo: (n: number) => `${n} min ago`,
    hoursAgo: (n: number) => `${n} h ago`,
    daysAgo: (n: number) => (n === 1 ? "1 day ago" : `${n} days ago`),
  },
  nav: {
    label: "Main",
    overview: "Overview",
    logs: "Logs",
    errors: "Errors",
    hosts: "Hosts",
  },
  layout: {
    skipToContent: "Skip to content",
    signOut: "Sign out",
    themeToLight: "Switch to light theme",
    themeToDark: "Switch to dark theme",
  },
  hosts: {
    groupLabel: "Host status",
    loading: "Checking hosts…",
    hubUnreachable: "Can't reach the hub",
    hubUnreachableHint: "Showing no host status until the hub answers again.",
    none: "No hosts configured",
    ok: "Reporting",
    stale: "Not reporting recently",
    down: "Unreachable",
    allOk: "All hosts reporting",
    someNotOk: (n: number) => `${plural(n, "host", "hosts")} not reporting`,
  },
  login: {
    title: "Sign in to Didban",
    username: "Username",
    password: "Password",
    submit: "Sign in",
    submitting: "Signing in…",
  },
  notFound: {
    title: "Page not found",
    body: "There is nothing at this address.",
    back: "Back to the overview",
  },
  placeholder: {
    comingSoon: "This page is coming soon.",
    overview: "Overview",
    app: "App",
    service: "Service",
    logs: "Logs",
    errors: "Errors",
    errorDetail: "Error",
    host: "Host",
  },
  errors: {
    invalidCredentials: "That username or password is not right.",
    rateLimitedNoTime:
      "Too many sign-in attempts. Please wait a while and try again.",
    rateLimited: (retry: string) =>
      `Too many sign-in attempts. Try again in ${retry}.`,
    logsUnavailable: "Logs are not available right now. Try again in a moment.",
    internal: "Something went wrong on the hub. Try again in a moment.",
    tooManyStreams:
      "Too many live log views are open. Close one and try again.",
    invalidQuery: "That search isn't valid.",
    invalidQueryWithReason: (reason: string) =>
      `That search isn't valid: ${reason}.`,
    unauthenticated: "Your session has ended. Please sign in again.",
    csrf: "Your session changed. Reload the page and try again.",
    notFound: "That item could not be found.",
    methodNotAllowed: "The hub does not support that action.",
    unsupported: "The hub could not understand that request.",
    network: "Can't reach the hub. Check your connection and try again.",
    unknown: "Something went wrong. Try again in a moment.",
  },
};

/** Turns any failure into a sentence for the user; raw codes and bodies are never shown. */
export function describeError(e: unknown): string {
  if (!(e instanceof ApiError)) return copy.errors.network;
  const m = copy.errors;
  switch (e.code) {
    case "invalid_credentials":
      return m.invalidCredentials;
    case "rate_limited":
      return e.retryAfter === undefined
        ? m.rateLimitedNoTime
        : m.rateLimited(retryIn(e.retryAfter));
    case "logs_unavailable":
      return m.logsUnavailable;
    case "internal":
      return m.internal;
    case "too_many_streams":
      return m.tooManyStreams;
    case "invalid_query":
      return e.detail ? m.invalidQueryWithReason(e.detail) : m.invalidQuery;
    case "unauthenticated":
      return m.unauthenticated;
    case "csrf":
      return m.csrf;
    case "not_found":
      return m.notFound;
    case "method_not_allowed":
      return m.methodNotAllowed;
    case "bad_request":
    case "unsupported_media_type":
    case "invalid_range":
    case "invalid_status":
      return m.unsupported;
    default:
      return m.unknown;
  }
}
