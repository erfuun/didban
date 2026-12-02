import { expect, test } from "bun:test";
import type { LogEvent } from "./api/types";
import { ApiError } from "./api/client";
import {
  BACKOFF_MAX_MS,
  BACKOFF_START_MS,
  LIVE_CAP,
  type EventSourceLike,
  type LiveState,
  type ProbeResult,
  appendCapped,
  nextBackoff,
  probeStream,
  subscribeLogs,
} from "./live";

function ev(n: number): LogEvent {
  return {
    host: "h",
    project: "p",
    service: "s",
    container: "c",
    time: "2026-11-27T10:00:00Z",
    level: "info",
    text: String(n),
    fingerprint: "",
    source: "docker",
  };
}

test("appendCapped keeps the newest events up to the cap", () => {
  const old = Array.from({ length: LIVE_CAP - 1 }, (_, i) => ev(i));
  const out = appendCapped(old, [ev(9001), ev(9002), ev(9003)]);
  expect(out).toHaveLength(LIVE_CAP);
  expect(out[0]?.text).toBe("2");
  expect(out.at(-1)?.text).toBe("9003");
  expect(appendCapped([], [ev(1)])).toHaveLength(1);
  const huge = Array.from({ length: LIVE_CAP + 10 }, (_, i) => ev(i));
  expect(appendCapped([], huge)).toHaveLength(LIVE_CAP);
  expect(appendCapped([ev(1)], [])).toEqual([ev(1)]);
});

test("backoff doubles from 1s and caps at 30s", () => {
  const seen = [BACKOFF_START_MS];
  for (let i = 0; i < 8; i++) seen.push(nextBackoff(seen.at(-1) ?? 0));
  expect(seen.slice(0, 6)).toEqual([1000, 2000, 4000, 8000, 16000, 30000]);
  expect(seen.at(-1)).toBe(BACKOFF_MAX_MS);
});

class FakeSource implements EventSourceLike {
  closed = false;
  listeners = new Map<string, ((e: { data: string }) => void)[]>();
  constructor(readonly url: string) {}
  addEventListener(type: string, fn: (e: { data: string }) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn]);
  }
  close() {
    this.closed = true;
  }
  emit(type: string, data = "") {
    for (const fn of this.listeners.get(type) ?? []) fn({ data });
  }
}

function harness(probeResults: ProbeResult[] = []) {
  const sources: FakeSource[] = [];
  const timers: { fn: () => void; ms: number; cancelled: boolean }[] = [];
  const states: LiveState[] = [];
  const events: LogEvent[] = [];
  const probes: string[] = [];
  const signals: AbortSignal[] = [];
  const stop = subscribeLogs(
    new URLSearchParams("host=h"),
    (e) => events.push(e),
    {
      onState: (s) => states.push(s),
      createSource: (url) => {
        const s = new FakeSource(url);
        sources.push(s);
        return s;
      },
      schedule: (fn, ms) => {
        const t = { fn, ms, cancelled: false };
        timers.push(t);
        return () => {
          t.cancelled = true;
        };
      },
      probe: async (url, signal) => {
        signals.push(signal);
        probes.push(url);
        return probeResults.shift() ?? { kind: "retry" };
      },
    },
  );
  const tick = () => new Promise((r) => setTimeout(r, 0));
  const fire = () => {
    const t = timers.find((x) => !x.cancelled);
    if (!t) throw new Error("no timer");
    t.cancelled = true;
    t.fn();
  };
  return { sources, timers, states, events, probes, signals, stop, tick, fire };
}

test("connects, reports open and delivers parsed log events only", () => {
  const h = harness();
  expect(h.sources[0]?.url).toBe("/api/live/logs?host=h");
  expect(h.states.at(-1)?.status).toBe("connecting");
  h.sources[0]?.emit("open");
  expect(h.states.at(-1)?.status).toBe("open");
  h.sources[0]?.emit("log", JSON.stringify(ev(1)));
  h.sources[0]?.emit("log", "{not json");
  h.sources[0]?.emit("log", JSON.stringify({ nope: true }));
  expect(h.events.map((e) => e.text)).toEqual(["1"]);
});

test("a drop after a successful open reconnects with backoff and no probe", async () => {
  const h = harness();
  h.sources[0]?.emit("open");
  h.sources[0]?.emit("error");
  expect(h.sources[0]?.closed).toBe(true);
  expect(h.states.at(-1)?.status).toBe("retrying");
  await h.tick();
  expect(h.probes).toHaveLength(0);
  expect(h.timers.at(-1)?.ms).toBe(1000);
  h.fire();
  expect(h.sources).toHaveLength(2);
  expect(h.states.at(-1)?.status).toBe("connecting");
});

test("failed attempts probe and double the delay; success resets it", async () => {
  const h = harness();
  h.sources[0]?.emit("error");
  await h.tick();
  expect(h.probes).toHaveLength(1);
  expect(h.timers.at(-1)?.ms).toBe(1000);
  h.fire();
  h.sources[1]?.emit("error");
  await h.tick();
  expect(h.probes).toHaveLength(2);
  expect(h.timers.at(-1)?.ms).toBe(2000);
  h.fire();
  h.sources[2]?.emit("open");
  const s = h.states.at(-1);
  expect(s?.status).toBe("open");
  // No attempt had opened before, so nothing can be missing.
  expect(s?.reconnected).toBe(false);
  // A successful open resets the delay, and a drop after it needs no probe.
  h.sources[2]?.emit("error");
  await h.tick();
  expect(h.probes).toHaveLength(2);
  expect(h.timers.at(-1)?.ms).toBe(1000);
});

test("reconnected is set only after an earlier attempt had opened", async () => {
  const h = harness();
  h.sources[0]?.emit("error");
  await h.tick();
  h.fire();
  h.sources[1]?.emit("open");
  expect(h.states.at(-1)?.reconnected).toBe(false);
  h.sources[1]?.emit("error");
  await h.tick();
  h.fire();
  h.sources[2]?.emit("open");
  expect(h.states.at(-1)?.reconnected).toBe(true);
});

test("unsubscribing aborts the pending probe", async () => {
  const h = harness();
  h.sources[0]?.emit("error");
  expect(h.signals[0]?.aborted).toBe(false);
  h.stop();
  expect(h.signals[0]?.aborted).toBe(true);
});

test("a probe that times out means retry, not stop", async () => {
  let aborted = false;
  const r = await probeStream("/x", new AbortController().signal, {
    timeoutMs: 10,
    checkSession: () => new Promise(() => {}),
    fetchFn: async () => {
      aborted = true;
      return new Response("", { status: 200 });
    },
  });
  expect(r.kind).toBe("retry");
  expect(aborted).toBe(false);
});

test("probe reports a 429 as retry with the hub's error and a 400 as stop", async () => {
  const mk = (status: number, error: string) => async () =>
    new Response(JSON.stringify({ error, detail: "bad" }), { status });
  const ok = async () => {};
  const a = await probeStream("/x", new AbortController().signal, {
    checkSession: ok,
    fetchFn: mk(429, "too_many_streams"),
  });
  expect(a.kind).toBe("retry");
  expect((a.error as ApiError).code).toBe("too_many_streams");
  const b = await probeStream("/x", new AbortController().signal, {
    checkSession: ok,
    fetchFn: mk(400, "invalid_query"),
  });
  expect(b.kind).toBe("stop");
});

test("first connection is not flagged as reconnected", () => {
  const h = harness();
  h.sources[0]?.emit("open");
  expect(h.states.at(-1)?.reconnected).toBe(false);
});

test("a stopped probe (lost session) ends the stream without reconnecting", async () => {
  const h = harness([
    { kind: "stop", error: new ApiError(401, "unauthenticated") },
  ]);
  h.sources[0]?.emit("error");
  await h.tick();
  expect(h.states.at(-1)?.status).toBe("failed");
  expect(h.timers.filter((t) => !t.cancelled)).toHaveLength(0);
  expect(h.sources).toHaveLength(1);
});

test("too many streams keeps retrying and reports the error", async () => {
  const h = harness([
    { kind: "retry", error: new ApiError(429, "too_many_streams") },
  ]);
  h.sources[0]?.emit("error");
  await h.tick();
  const s = h.states.at(-1);
  expect(s?.status).toBe("retrying");
  const err = s?.error as ApiError;
  expect(err.code).toBe("too_many_streams");
  expect(h.timers.at(-1)?.ms).toBe(1000);
  h.fire();
  h.sources[1]?.emit("open");
  expect(h.states.at(-1)?.error).toBeUndefined();
});

test("unsubscribing closes the source and clears timers", async () => {
  const h = harness();
  h.sources[0]?.emit("error");
  await h.tick();
  h.stop();
  expect(h.timers.every((t) => t.cancelled)).toBe(true);
  expect(h.sources[0]?.closed).toBe(true);
  const before = h.states.length;
  h.stop();
  expect(h.states.length).toBe(before);
});

test("unsubscribing while a probe is pending prevents the reconnect", async () => {
  const h = harness();
  h.sources[0]?.emit("error");
  h.stop();
  await h.tick();
  expect(h.timers).toHaveLength(0);
  expect(h.sources).toHaveLength(1);
});

test("events after unsubscribe are ignored", () => {
  const h = harness();
  const s = h.sources[0];
  h.stop();
  s?.emit("log", JSON.stringify(ev(1)));
  expect(h.events).toHaveLength(0);
});
