import { expect, test } from "bun:test";
import { ApiError } from "./api/client";
import { copy, describeError } from "./copy";

const err = (
  status: number,
  code: string,
  extra?: { detail?: string; retryAfter?: number },
) => new ApiError(status, code, extra?.detail, extra?.retryAfter);

// Covers the codes of internal/hub/api and internal/hub/auth the UI can meet; the
// rest (bad_request, invalid_range, invalid_status, unsupported_media_type)
// share one generic message.
test("known codes map to friendly copy without leaking the raw code", () => {
  for (const code of [
    "invalid_credentials",
    "rate_limited",
    "logs_unavailable",
    "internal",
    "too_many_streams",
    "invalid_query",
    "unauthenticated",
    "csrf",
    "not_found",
    "method_not_allowed",
    "bad_request",
    "invalid_range",
    "invalid_status",
    "unsupported_media_type",
  ]) {
    const text = describeError(err(400, code));
    expect(text.length).toBeGreaterThan(10);
    expect(text).not.toContain("_");
  }
});

test("rate_limited says when to retry", () => {
  expect(describeError(err(429, "rate_limited", { retryAfter: 45 }))).toContain(
    "45 seconds",
  );
  expect(
    describeError(err(429, "rate_limited", { retryAfter: 600 })),
  ).toContain("10 minutes");
  expect(describeError(err(429, "rate_limited", { retryAfter: 61 }))).toContain(
    "2 minutes",
  );
  expect(describeError(err(429, "rate_limited"))).toBe(
    copy.errors.rateLimitedNoTime,
  );
});

test("invalid_query includes the server's reason", () => {
  expect(
    describeError(err(400, "invalid_query", { detail: "text is too long" })),
  ).toContain("text is too long");
});

test("unknown codes and network failures fall back to generic copy", () => {
  expect(describeError(err(500, "weird"))).toBe(copy.errors.unknown);
  expect(describeError(new TypeError("Failed to fetch"))).toBe(
    copy.errors.network,
  );
});
