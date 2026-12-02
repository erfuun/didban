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
    none: "—",
    percent: "%",
    pathSeparator: " / ",
    minAgo: (n: number) => `${n} min ago`,
    hoursAgo: (n: number) => `${n} h ago`,
    daysAgo: (n: number) => (n === 1 ? "1 day ago" : `${n} days ago`),
    due: "due now",
    inMin: (n: number) => `in ${n} min`,
    inHours: (n: number) => `in ${n} h`,
    inDays: (n: number) => (n === 1 ? "in 1 day" : `in ${n} days`),
  },
  status: {
    running: "Running",
    unhealthy: "Unhealthy",
    starting: "Starting",
    restarting: "Restarting",
    degraded: "Degraded",
    stopped: (state: string) => `Stopped (${state})`,
    unknown: "Unknown (host unreachable)",
    unknownPending: "Unknown",
    dotTitle: (name: string, label: string) => `${name}: ${label}`,
    dotLabel: (name: string, label: string) =>
      `${name}, ${label}. Open service`,
  },
  load: {
    loading: "Loading…",
    empty: "Nothing to show yet.",
    refreshFailed: (reason: string) =>
      `Could not refresh. Showing the last data. ${reason}`,
  },
  problems: {
    title: "Problems",
    appDown: (app: string) => `${app} has a service that is down`,
    checkFailing: (label: string, summary: string) =>
      summary ? `${label} is failing: ${summary}` : `${label} is failing`,
    hostNotOk: (host: string, state: string) => `${host}: ${state}`,
  },
  overview: {
    title: "Overview",
    apps: "Apps",
    hosts: "Hosts",
    errors: "Top errors, last 24 h",
    revision: "Revision",
    noApps: "No apps configured.",
    noHosts: "No hosts configured.",
    noErrors: "No errors in the last 24 hours.",
    revisionUnknown: "unknown",
    servicesLabel: "Services",
    columnApp: "App",
  },
  dashboard: {
    monitor: "Monitor",
    hostsGroup: "Hosts",
    systemOk: "All systems operational",
    systemIssues: (n: number) => plural(n, "issue", "issues"),
    kpi: {
      apps: "Apps healthy",
      services: "Services running",
      hosts: "Hosts reporting",
      cpu: "Average CPU",
      ofTotal: (n: number, total: number) => `${n} of ${total}`,
      allGood: "All healthy",
      appsDown: (n: number) => `${n} down`,
      servicesDown: (n: number) => `${n} not running`,
      hostsDown: (n: number) => `${n} not reporting`,
    },
    units: {
      percent: "Percent",
      megabytes: "Megabytes",
      load: "1-minute load against vCPUs",
    },
    appStatus: {
      ok: "Healthy",
      warn: "Degraded",
      down: "Down",
      unknown: "Unknown",
    },
    charts: "Resource usage",
    containers: "Containers",
    signedIn: "Signed in",
    pageTitle: (t: string) => `${t} · Didban`,
    updated: (ago: string) => `Updated ${ago}`,
    expand: "Expand sidebar",
    hero: {
      okTitle: "All systems operational",
      okBody: (apps: number, hosts: number) =>
        `${plural(apps, "app", "apps")} and ${plural(hosts, "host", "hosts")} are healthy.`,
      badTitle: (n: number) =>
        n === 1 ? "1 issue needs attention" : `${n} issues need attention`,
      badBody: "Start with the items below.",
    },
  },
  units: {
    title: "Units",
    hint: "systemd units this host reports",
    columns: {
      unit: "Unit",
      state: "State",
      result: "Last run",
      finished: "Finished",
      next: "Next run",
    },
    succeeded: "Succeeded",
    failed: (result: string) => (result ? `Failed (${result})` : "Failed"),
    neverRan: "Not run since boot",
    running: "Running now",
    logs: "Logs",
    openLogs: (unit: string) => `Open logs of ${unit}`,
  },
  database: {
    nav: "Database",
    title: "Database",
    none: "No database host reports to Didban yet.",
    noPostgres: "No PostgreSQL statistics for this host yet.",
    postgres: "PostgreSQL",
    status: { up: "Up", down: "Down" },
    version: (v: string) => `Version ${v}`,
    connections: "Connections",
    connectionsOf: (used: number, max: number) => `${used} of ${max}`,
    idleInTx: "Idle in transaction",
    waitingLocks: "Waiting locks",
    longestQuery: "Longest running query",
    longestXact: "Longest open transaction",
    nothingRunning: "Nothing is running.",
    activityMeta: (secs: string, db: string, app: string) =>
      [secs, db && `database ${db}`, app && `app ${app}`]
        .filter(Boolean)
        .join(" · "),
    databases: "Databases",
    columns: {
      name: "Database",
      size: "Size",
      cache: "Cache hit",
      deadlocks: "Deadlocks",
      temp: "Temp files",
    },
    byState: "Connections by state",
    stale: "Statistics are out of date.",
    backups: "Backups",
    noBackups: "No backup units are reported by this host.",
    backupColumns: {
      unit: "Backup",
      status: "Status",
      finished: "Last finished",
      next: "Next run",
    },
    backupOk: "Succeeded",
    backupRunning: "Running now",
    backupFailed: (result: string, code: number) =>
      result ? `Failed (${result}, exit ${code})` : "Failed",
    backupUnknown: "No run since boot",
    hostStale: "This host is not reporting.",
  },
  checks: {
    title: "Checks",
    none: "No checks run for this yet.",
    columns: {
      check: "Check",
      status: "Status",
      result: "Result",
      updated: "Updated",
    },
    status: {
      ok: "OK",
      warn: "Warning",
      down: "Failing",
      unknown: "Unknown (host unreachable)",
    },
    stale: "no recent result",
    allOk: (n: number) => (n === 1 ? "1 check OK" : `All ${n} checks OK`),
    moreOk: (n: number) => `+${n} OK`,
    noneShort: "No checks",
    because: (labels: string) => `Needs attention: ${labels}`,
    metrics: {
      cert_days: (n: number) => `Certificate ${n} d`,
      latency_ms: (n: number) => `${n} ms`,
      messages: (n: number) => `${n} waiting`,
      queues: (n: number) => (n === 1 ? "1 queue" : `${n} queues`),
      units: (n: number) => (n === 1 ? "1 unit" : `${n} units`),
    } as Record<string, (n: number) => string>,
    details: "Details",
    dotTitle: (label: string, status: string, summary: string) =>
      summary ? `${label}: ${status}. ${summary}` : `${label}: ${status}`,
    dotLabel: (label: string, status: string) =>
      `${label}, ${status}. Open app`,
    group: "Checks",
  },
  hostCard: {
    cpu: "CPU",
    memory: "Memory",
    disk: "Disk",
    load: "Load",
    loadValue: (load: string, cpus: number) => `${load} of ${cpus} vCPU`,
    sparkLabel: "CPU over the last hour",
    lastSeen: (ago: string) => `last seen ${ago}`,
    neverSeen: "never seen",
  },
  appPage: {
    back: "All apps",
    services: "Services",
    errors: "Errors",
    noServices: "This app has no services.",
    noErrors: "No errors for this app.",
    columns: {
      service: "Service",
      status: "Status",
      uptime: "Uptime",
      restarts: "Restarts",
      cpu: "CPU",
      memory: "Memory",
      revision: "Revision",
    },
  },
  servicePage: {
    errors: "Errors",
    noErrors: "No errors for this service.",
    cpuChart: "CPU, last hour",
    memChart: "Memory, last hour",
    cpuSeries: "CPU",
    memSeries: "Memory",
    noSeries: "No measurements in the last hour.",
    restarts: "Restarts",
    uptime: "Uptime",
    host: "Host",
    revision: "Revision",
    status: "Status",
  },
  errorList: {
    seen: (n: string) => `${n} in 24 h`,
    total: (n: string) => `${n} in total`,
    lastSeen: (ago: string) => `last seen ${ago}`,
    sparkLabel: "Occurrences per hour, last 24 hours",
    lastSeenUnknown: "last seen: unknown",
    statuses: {
      new: "New",
      seen: "Seen",
      resolved: "Resolved",
      ignored: "Ignored",
    },
  },
  errorsPage: {
    title: "Errors",
    statusFilter: "Show errors that are",
    empty: "No errors match this filter.",
  },
  errorDetail: {
    back: "All errors",
    status: "Status",
    setStatus: "Change status",
    actions: {
      new: "Reopen",
      seen: "Mark seen",
      resolved: "Resolve",
      ignored: "Ignore",
    },
    firstSeen: "First seen",
    lastSeen: "Last seen",
    occurrences: "Occurrences",
    sample: "Latest occurrence",
    noSample:
      "No log line for this error could be found. It may have aged out of the logs.",
    sampleTime: "Time",
    container: "Container",
    host: "Host",
    openLogs: "Open logs around this",
    saving: "Saving…",
  },
  traceback: {
    exception: "Exception",
    appFrame: "Your code",
    location: (line: number, fn: string) =>
      fn ? `line ${line}, in ${fn}` : `line ${line}`,
    libraryFrames: (n: number) =>
      n === 1 ? "1 library frame" : `${n} library frames`,
    hideLibraryFrames: (n: number) =>
      n === 1 ? "Hide 1 library frame" : `Hide ${n} library frames`,
  },
  hostPage: {
    back: "Overview",
    range: "Time range",
    ranges: { "1h": "1 h", "24h": "24 h", "7d": "7 d", "30d": "30 d" },
    cpuChart: "CPU",
    loadChart: "Load",
    memChart: "Memory",
    diskChart: "Highest disk usage",
    cpuSeries: "CPU",
    loadSeries: "Load (1 min)",
    vcpuSeries: "vCPUs",
    memSeries: "Memory",
    diskSeries: "Disk",
    noSeries: "No measurements in this time range.",
    topCpu: "Top containers by CPU",
    topMem: "Top containers by memory",
    noContainers: "No containers reported.",
    columns: { service: "Service", cpu: "CPU", memory: "Memory" },
    lastError: "Last error",
  },
  logs: {
    title: "Logs",
    filters: "Log filters",
    host: "Host",
    app: "App",
    allApps: "All apps",
    services: "Services",
    noServices: "No services",
    levels: "Levels",
    search: "Search text",
    searchPlaceholder: "Search log lines",
    regex: "Regex",
    regexHint: "Match with a regular expression",
    range: "Time range",
    ranges: {
      live: "Live",
      "15m": "15 min",
      "1h": "1 h",
      "6h": "6 h",
      "24h": "24 h",
      custom: "Custom",
    },
    from: "From",
    to: "To",
    apply: "Apply",
    badRange: "Choose a start time that is before the end time.",
    levelNames: {
      debug: "Debug",
      info: "Info",
      warning: "Warning",
      error: "Error",
      critical: "Critical",
    } as Record<string, string>,
    noHosts: "No hosts configured.",
    pickingHost: "Choosing a host…",
    listLabel: "Log lines",
    liveListLabel: "Live log lines",
    empty: "No log lines match this filter.",
    liveWaiting: "Waiting for new log lines…",
    truncated: (n: string) =>
      `Showing the newest ${n} lines. Narrow the filter or the time range to see older ones.`,
    refresh: "Refresh",
    refreshing: "Refreshing…",
    copyLink: "Copy link",
    linkCopied: "Link copied.",
    copyFailed: "Could not copy the link. Copy it from the address bar.",
    download: "Download",
    openInLogs: "Open in Logs",
    liveTitle: "Live logs",
    invalidService:
      "Live logs are not available: this app or service name is not valid.",
    jumpToLatest: "Jump to latest",
    paused: "Auto-scroll is paused while you scroll up.",
    connecting: "Connecting to live logs…",
    retrying: "Live connection lost. Reconnecting…",
    reconnected: "Reconnected. Some lines may be missing.",
    streamFailed: "Live logs stopped.",
    showMore: (n: string, one: boolean) =>
      one ? `Show ${n} more line` : `Show ${n} more lines`,
    showLess: "Show less",
    showContext: "Show context",
    hideContext: "Hide context",
    contextTitle: "Lines around the selected event",
    contextLoading: "Loading context…",
    contextBefore: "Earlier lines",
    contextAfter: "Later lines",
    anchor: "Selected event",
    outage: (host: string, span: string) =>
      `Didban was not collecting from ${host} ${span}; lines may be missing.`,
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
    tagline: "Know what is running, and what just broke.",
    points: [
      "Live status for every app and host",
      "Logs and grouped errors in one place",
      "Self-hosted, with no data leaving your servers",
    ],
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
