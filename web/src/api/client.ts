import type { Me } from "./types";

/** A non-2xx API answer. `code` is the hub's `error` field, or "unknown". */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly detail?: string;
  /** Seconds from a Retry-After header, when the hub sent one. */
  readonly retryAfter?: number;
  /** The hub's own explanation of a rejected setting, safe to show. */
  readonly reason?: string;

  constructor(
    status: number,
    code: string,
    detail?: string,
    retryAfter?: number,
    reason?: string,
  ) {
    super(code);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.detail = detail;
    this.retryAfter = retryAfter;
    this.reason = reason;
  }
}

/**
 * Returns `next` as a path to follow after login, or "/" when it is not a
 * plain same-origin path. Guards against open redirects via `//host`,
 * `/\host`, absolute URLs and tab/newline tricks the URL parser strips.
 */
export function safeNext(
  next: string | null | undefined,
  origin: string,
): string {
  if (
    !next ||
    !next.startsWith("/") ||
    next.startsWith("//") ||
    next.startsWith("/\\")
  )
    return "/";
  try {
    const u = new URL(next, origin);
    if (u.origin !== origin || u.pathname.startsWith("/login")) return "/";
    return u.pathname + u.search + u.hash;
  } catch {
    return "/";
  }
}

/** The post-login destination from a `?next=` query string. */
export function nextFromSearch(search: string, origin: string): string {
  return safeNext(new URLSearchParams(search).get("next"), origin);
}

function redirectToLogin() {
  const loc = globalThis.location;
  // Already on the login page: redirecting again would loop.
  if (loc.pathname === "/login") return;
  loc.assign(`/login?next=${encodeURIComponent(loc.pathname + loc.search)}`);
}

export async function toError(res: Response): Promise<ApiError> {
  let code = "unknown";
  let detail: string | undefined;
  let reason: string | undefined;
  try {
    const body = (await res.json()) as {
      error?: unknown;
      detail?: unknown;
      message?: unknown;
    };
    if (typeof body.error === "string") code = body.error;
    if (typeof body.detail === "string") detail = body.detail;
    if (typeof body.message === "string") reason = body.message;
  } catch {
    // Not a hub error body (for example a proxy page); the status still tells.
  }
  const retry = Number.parseInt(res.headers.get("Retry-After") ?? "", 10);
  return new ApiError(
    res.status,
    code,
    detail,
    Number.isFinite(retry) ? retry : undefined,
    reason,
  );
}

let mePromise: Promise<Me> | null = null;

/** Drops the cached session so the next call fetches a fresh CSRF token. */
export function clearMe() {
  mePromise = null;
}

/** The current session, fetched once and cached. */
export function getMe(): Promise<Me> {
  if (!mePromise) {
    const p = fetchMe();
    mePromise = p;
    p.catch(() => {
      if (mePromise === p) mePromise = null;
    });
  }
  return mePromise;
}

async function fetchMe(): Promise<Me> {
  const res = await fetch("/api/me", { credentials: "same-origin" });
  if (!res.ok) throw await failed(res);
  return (await res.json()) as Me;
}

async function failed(res: Response): Promise<ApiError> {
  const err = await toError(res);
  if (err.status === 401) {
    clearMe();
    redirectToLogin();
  }
  return err;
}

async function send(
  method: string,
  path: string,
  body: unknown,
  params?: URLSearchParams,
): Promise<Response> {
  const query = params?.toString();
  const url = query ? `${path}?${query}` : path;
  const once = async (): Promise<Response> => {
    const me = await getMe();
    const headers: Record<string, string> = { "X-CSRF-Token": me.csrf };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    return fetch(url, {
      method,
      headers,
      credentials: "same-origin",
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  };

  let res = await once();
  if (res.ok) return res;
  let err = await toError(res);
  if (err.status === 403 && err.code === "csrf") {
    // The token went stale (session rotated elsewhere): refetch it and retry once.
    clearMe();
    res = await once();
    if (res.ok) return res;
    err = await toError(res);
  }
  if (err.status === 401) {
    clearMe();
    redirectToLogin();
  }
  throw err;
}

export const api = {
  async get<T>(path: string, params?: URLSearchParams): Promise<T> {
    const res = await send("GET", path, undefined, params);
    try {
      return (await res.json()) as T;
    } catch {
      throw new ApiError(res.status, "unknown");
    }
  },

  async post(path: string, body?: unknown): Promise<void> {
    await send("POST", path, body);
  },

  /** A write whose answer is data: the saved settings, or the result of a test. */
  async send<T>(method: "PUT" | "POST", path: string, body?: unknown): Promise<T> {
    const res = await send(method, path, body);
    try {
      return (await res.json()) as T;
    } catch {
      throw new ApiError(res.status, "unknown");
    }
  },

  /** Login is unauthenticated: no CSRF token, and a 401 is a wrong password, not a lost session. */
  async login(username: string, password: string): Promise<void> {
    const res = await fetch("/api/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify({ username, password }),
    });
    if (!res.ok) throw await toError(res);
    clearMe();
  },

  async logout(): Promise<void> {
    try {
      await send("POST", "/api/logout", undefined);
    } finally {
      clearMe();
    }
  },
};
