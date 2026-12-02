import { expect, test } from "bun:test";
import type { Outage } from "./api/types";
import { mergeOutages } from "./outages";

const o = (host: string, stream: string, from: string, to: string): Outage => ({
  host,
  stream,
  from,
  to,
});

test("one host outage across several streams is one span", () => {
  const spans = mergeOutages([
    o("risweb", "web", "2026-11-27T10:00:05Z", "2026-11-27T10:05:00Z"),
    o("risweb", "worker", "2026-11-27T10:00:00Z", "2026-11-27T10:04:00Z"),
    o("risweb", "nginx", "2026-11-27T10:01:00Z", "2026-11-27T10:06:00Z"),
  ]);
  expect(spans).toEqual([
    {
      host: "risweb",
      from: "2026-11-27T10:00:00Z",
      to: "2026-11-27T10:06:00Z",
    },
  ]);
});

test("touching spans merge even when fractional digits differ", () => {
  const spans = mergeOutages([
    o("risweb", "web", "2026-11-27T10:00:00Z", "2026-11-27T10:05:00.5Z"),
    o(
      "risweb",
      "worker",
      "2026-11-27T10:05:00.500000000Z",
      "2026-11-27T10:07:00Z",
    ),
  ]);
  expect(spans).toEqual([
    {
      host: "risweb",
      from: "2026-11-27T10:00:00Z",
      to: "2026-11-27T10:07:00Z",
    },
  ]);
});

test("separate outages and separate hosts stay apart", () => {
  const spans = mergeOutages([
    o("web2", "web", "2026-11-27T10:00:00Z", "2026-11-27T10:05:00Z"),
    o("risweb", "web", "2026-11-27T11:00:00Z", "2026-11-27T11:05:00Z"),
    o("risweb", "web", "2026-11-27T10:00:00Z", "2026-11-27T10:05:00Z"),
  ]);
  expect(spans).toEqual([
    {
      host: "risweb",
      from: "2026-11-27T10:00:00Z",
      to: "2026-11-27T10:05:00Z",
    },
    {
      host: "risweb",
      from: "2026-11-27T11:00:00Z",
      to: "2026-11-27T11:05:00Z",
    },
    { host: "web2", from: "2026-11-27T10:00:00Z", to: "2026-11-27T10:05:00Z" },
  ]);
});

test("a span with an unreadable time is kept unmerged", () => {
  const spans = mergeOutages([
    o("risweb", "web", "bad", "2026-11-27T10:05:00Z"),
    o("risweb", "worker", "2026-11-27T10:00:00Z", "2026-11-27T10:05:00Z"),
  ]);
  expect(spans).toHaveLength(2);
});
