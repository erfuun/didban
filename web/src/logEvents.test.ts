import { expect, test } from "bun:test";
import type { LogEvent } from "./api/types";
import {
  downloadName,
  eventKey,
  extraLines,
  firstLine,
  isErrorLevel,
  logsToText,
  splitContext,
} from "./logEvents";

function ev(text: string, time = "2026-11-27T10:00:00Z"): LogEvent {
  return {
    host: "h",
    project: "p",
    service: "web",
    container: "c1",
    time,
    level: "info",
    text,
    fingerprint: "",
    source: "docker",
  };
}

test("first line and extra lines", () => {
  expect(firstLine("a\nb\nc")).toBe("a");
  expect(extraLines("a\nb\nc")).toBe(2);
  expect(extraLines("single")).toBe(0);
});

test("error levels", () => {
  expect(isErrorLevel("error")).toBe(true);
  expect(isErrorLevel("critical")).toBe(true);
  expect(isErrorLevel("warning")).toBe(false);
});

test("event keys are stable per event and unique", () => {
  const a = ev("a");
  const b = ev("a");
  expect(eventKey(a)).toBe(eventKey(a));
  expect(eventKey(a)).not.toBe(eventKey(b));
});

test("download name is sanitized", () => {
  const n = downloadName(
    {
      host: "App Host/../x",
      project: "my app",
      services: [],
      levels: [],
      regex: false,
      range: "1h",
    },
    new Date("2026-11-27T10:00:00Z"),
  );
  expect(n).toMatch(/^[a-z0-9_.-]+\.txt$/);
  expect(n).not.toContain("/");
  expect(n).toContain("20261127");
});

test("logsToText writes one line per event, multi-line text intact", () => {
  expect(logsToText([ev("a"), ev("b\nc")])).toBe(
    "2026-11-27T10:00:00Z info web a\n2026-11-27T10:00:00Z info web b\nc\n",
  );
});

test("splitContext removes the anchor from both sides", () => {
  const anchor = ev("x", "2026-11-27T10:00:05Z");
  const r = splitContext(
    {
      before: [ev("1", "2026-11-27T10:00:01Z")],
      after: [anchor, ev("2", "2026-11-27T10:00:06Z")],
    },
    anchor,
  );
  expect(r.before.map((e) => e.text)).toEqual(["1"]);
  expect(r.after.map((e) => e.text)).toEqual(["2"]);
});
