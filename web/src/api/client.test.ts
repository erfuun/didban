import { afterEach, beforeEach, expect, test } from "bun:test";
import { ApiError, api, clearMe, nextFromSearch, safeNext } from "./client";

type Call = { url: string; method: string; headers: Headers; body?: string };

let calls: Call[];
let replies: Response[];
let assigned: string[];
const realFetch = globalThis.fetch;
const origin = "https://hub.test:8443";

function json(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}
const me = (csrf = "abc") => json(200, { username: "admin", csrf });
const noContent = () => new Response(null, { status: 204 });

function setLocation(pathname: string, search = "") {
  assigned = [];
  globalThis.location = {
    origin,
    pathname,
    search,
    assign: (u: string) => assigned.push(u),
  } as unknown as Location;
}

beforeEach(() => {
  calls = [];
  replies = [];
  clearMe();
  setLocation("/apps/afraz", "?tab=errors");
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const call: Call = {
      url: String(input),
      method: init?.method ?? "GET",
      headers: new Headers(init?.headers),
      body: init?.body as string | undefined,
    };
    calls.push(call);
    const next = replies.shift();
    if (!next) throw new Error(`unexpected fetch ${call.method} ${call.url}`);
    return next;
  }) as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = realFetch;
});

test("post attaches csrf header", async () => {
  replies = [me("abc"), noContent()];
  await api.post("/api/errors/7/status", { status: "seen" });
  expect(calls[0]?.url).toBe("/api/me");
  const post = calls[1];
  expect(post?.method).toBe("POST");
  expect(post?.headers.get("X-CSRF-Token")).toBe("abc");
  expect(post?.headers.get("Content-Type")).toBe("application/json");
  expect(post?.body).toBe('{"status":"seen"}');
});

test("me is fetched once and cached", async () => {
  replies = [me(), json(200, { a: 1 }), json(200, { a: 2 })];
  await api.get("/api/overview");
  await api.get("/api/overview");
  expect(calls.filter((c) => c.url === "/api/me")).toHaveLength(1);
});

test("get appends params and decodes json", async () => {
  replies = [me(), json(200, { ok: true })];
  const out = await api.get<{ ok: boolean }>(
    "/api/logs",
    new URLSearchParams({ q: "a b" }),
  );
  expect(out).toEqual({ ok: true });
  expect(calls[1]?.url).toBe("/api/logs?q=a+b");
});

test("401 redirects to login with next", async () => {
  replies = [me(), json(401, { error: "unauthenticated" })];
  const err = await api.get("/api/overview").catch((e: ApiError) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err).toMatchObject({ status: 401 });
  expect(assigned).toEqual(["/login?next=%2Fapps%2Fafraz%3Ftab%3Derrors"]);
});

test("401 on the login page never redirects again", async () => {
  setLocation("/login", "?next=%2F");
  replies = [json(401, { error: "unauthenticated" })];
  await api.get("/api/overview").catch(() => {});
  expect(assigned).toEqual([]);
});

test("403 csrf refetches me and retries once", async () => {
  replies = [me("old"), json(403, { error: "csrf" }), me("new"), noContent()];
  await api.post("/api/errors/1/status", { status: "seen" });
  expect(calls.map((c) => c.headers.get("X-CSRF-Token"))).toEqual([
    null,
    "old",
    null,
    "new",
  ]);
});

test("a second csrf failure is surfaced, not retried again", async () => {
  replies = [
    me("a"),
    json(403, { error: "csrf" }),
    me("b"),
    json(403, { error: "csrf" }),
  ];
  const err = await api.post("/api/x").catch((e: ApiError) => e);
  expect(err).toMatchObject({ status: 403, code: "csrf" });
  expect(calls).toHaveLength(4);
});

test("non-2xx throws ApiError with code and detail", async () => {
  replies = [me(), json(400, { error: "invalid_query", detail: "bad regex" })];
  const err = await api.get("/api/logs").catch((e: ApiError) => e);
  expect(err).toMatchObject({
    status: 400,
    code: "invalid_query",
    detail: "bad regex",
  });
});

test("a non-json error body still becomes an ApiError", async () => {
  replies = [me(), new Response("<html>bad gateway</html>", { status: 502 })];
  const err = await api.get("/api/overview").catch((e: ApiError) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err).toMatchObject({ status: 502, code: "unknown" });
});

test("login posts json without csrf, keeps 401 on the page and reads Retry-After", async () => {
  setLocation("/somewhere");
  replies = [json(401, { error: "invalid_credentials" })];
  const bad = await api.login("admin", "nope").catch((e: ApiError) => e);
  expect(bad).toMatchObject({ status: 401, code: "invalid_credentials" });
  expect(calls[0]?.headers.get("Content-Type")).toBe("application/json");
  expect(calls[0]?.headers.get("X-CSRF-Token")).toBeNull();
  expect(assigned).toEqual([]);

  replies = [json(429, { error: "rate_limited" }, { "Retry-After": "120" })];
  const limited = await api.login("admin", "nope").catch((e: ApiError) => e);
  expect(limited).toMatchObject({
    status: 429,
    code: "rate_limited",
    retryAfter: 120,
  });
});

test("login and logout clear the cached session", async () => {
  replies = [me("one"), json(200, {})];
  await api.get("/api/overview");
  replies = [noContent(), me("two"), noContent()];
  await api.login("admin", "pw");
  await api.post("/api/x");
  expect(calls.at(-1)?.headers.get("X-CSRF-Token")).toBe("two");

  replies = [noContent(), me("three"), noContent()];
  await api.logout();
  expect(calls.at(-1)?.url).toBe("/api/logout");
  await api.post("/api/y");
  expect(calls.at(-1)?.headers.get("X-CSRF-Token")).toBe("three");
});

test("safeNext only follows same-origin relative paths", () => {
  expect(safeNext("/apps/afraz?tab=errors", origin)).toBe(
    "/apps/afraz?tab=errors",
  );
  expect(safeNext("/logs#top", origin)).toBe("/logs#top");
  for (const bad of [
    null,
    "",
    "logs",
    "//evil.example",
    "/\\evil.example",
    "/\t/evil.example",
    "https://evil.example/",
    "javascript:alert(1)",
    "/login?next=/",
  ]) {
    expect(safeNext(bad, origin)).toBe("/");
  }
});

test("nextFromSearch decodes the query and still rejects off-origin targets", () => {
  expect(nextFromSearch("?next=%2Flogs%3Fq%3Dx", origin)).toBe("/logs?q=x");
  expect(nextFromSearch("?next=%2F%2Fevil.example", origin)).toBe("/");
  expect(nextFromSearch("?next=%2F%5Cevil.example", origin)).toBe("/");
  expect(nextFromSearch("", origin)).toBe("/");
});
