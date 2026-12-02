import { expect, test } from "bun:test";
import {
  type LogsSearch,
  isLabel,
  logsAround,
  patchSearch,
  stripDefaults,
  toApiParams,
  toOutageParams,
  validateLogsSearch,
} from "./logsSearch";

const base: LogsSearch = {
  host: "risweb",
  services: [],
  levels: [],
  regex: false,
  range: "1h",
};
const now = new Date("2026-11-27T10:00:00Z");

test("invalid labels fall back", () => {
  const s = validateLogsSearch({ host: "risweb", project: "x y" });
  expect(s.project).toBeUndefined();
  expect(validateLogsSearch({ host: "Bad Host" }).host).toBe("");
  expect(validateLogsSearch({}).host).toBe("");
  expect(validateLogsSearch({ host: "risweb" }).host).toBe("risweb");
});

test("services parse from array or single, dropping invalid labels", () => {
  expect(validateLogsSearch({ host: "h", services: "web" }).services).toEqual([
    "web",
  ]);
  expect(
    validateLogsSearch({ host: "h", services: ["web", "bad one", "web", "db"] })
      .services,
  ).toEqual(["web", "db"]);
  expect(validateLogsSearch({ host: "h", services: 5 }).services).toEqual([
    "5",
  ]);
  expect(validateLogsSearch({ host: "h", services: {} }).services).toEqual([]);
});

test("levels keep only the levels the server emits", () => {
  expect(
    validateLogsSearch({ host: "h", levels: ["error", "bogus", "warning"] })
      .levels,
  ).toEqual(["error", "warning"]);
  expect(validateLogsSearch({ host: "h", levels: "info" }).levels).toEqual([
    "info",
  ]);
  expect(validateLogsSearch({ host: "h", levels: ["unknown"] }).levels).toEqual(
    [],
  );
});

test("range falls back to 1h unless valid", () => {
  expect(validateLogsSearch({ host: "h" }).range).toBe("1h");
  expect(validateLogsSearch({ host: "h", range: "2w" }).range).toBe("1h");
  expect(validateLogsSearch({ host: "h", range: "live" }).range).toBe("live");
  expect(validateLogsSearch({ host: "h", range: "6h" }).range).toBe("6h");
});

test("custom range needs a valid from before to", () => {
  const ok = validateLogsSearch({
    host: "h",
    range: "custom",
    from: "2026-11-27T08:00:00Z",
    to: "2026-11-27T09:00:00Z",
  });
  expect(ok.range).toBe("custom");
  expect(ok.from).toBe("2026-11-27T08:00:00Z");
  for (const bad of [
    { from: "nope", to: "2026-11-27T09:00:00Z" },
    { from: "2026-11-27T08:00:00Z" },
    { from: "2026-11-27T10:00:00Z", to: "2026-11-27T09:00:00Z" },
    { from: "2026-11-27", to: "2026-11-28" },
  ]) {
    const s = validateLogsSearch({ host: "h", range: "custom", ...bad });
    expect(s.range).toBe("1h");
    expect(s.from).toBeUndefined();
  }
  // Stray from/to are dropped for a preset range.
  const preset = validateLogsSearch({
    host: "h",
    range: "6h",
    from: "2026-11-27T08:00:00Z",
    to: "2026-11-27T09:00:00Z",
  });
  expect(preset.from).toBeUndefined();
});

test("regex and text", () => {
  expect(validateLogsSearch({ host: "h" }).regex).toBe(false);
  expect(validateLogsSearch({ host: "h", regex: true }).regex).toBe(true);
  expect(validateLogsSearch({ host: "h", regex: "1" }).regex).toBe(true);
  expect(validateLogsSearch({ host: "h", regex: "yes" }).regex).toBe(false);
  expect(validateLogsSearch({ host: "h", q: "" }).q).toBeUndefined();
  expect(validateLogsSearch({ host: "h", q: "x".repeat(300) }).q).toHaveLength(
    200,
  );
});

test("range preset gives from/to", () => {
  const p = toApiParams({ ...base, range: "15m" }, now);
  expect(p.get("from")).toBe("2026-11-27T09:45:00.000Z");
  expect(p.get("to")).toBe("2026-11-27T10:00:00.000Z");
});

test("live range omits from/to", () => {
  const p = toApiParams({ ...base, range: "live" }, now);
  expect(p.has("from")).toBe(false);
  expect(p.has("to")).toBe(false);
});

test("custom range passes its own bounds", () => {
  const p = toApiParams(
    {
      ...base,
      range: "custom",
      from: "2026-11-27T08:00:00Z",
      to: "2026-11-27T09:00:00Z",
    },
    now,
  );
  expect(p.get("from")).toBe("2026-11-27T08:00:00.000Z");
  expect(p.get("to")).toBe("2026-11-27T09:00:00.000Z");
});

test("services and levels are repeated keys", () => {
  const p = toApiParams(
    {
      ...base,
      project: "ris",
      services: ["web", "worker"],
      levels: ["error", "critical"],
      q: "boom",
    },
    now,
    500,
  );
  expect(p.getAll("service")).toEqual(["web", "worker"]);
  expect(p.getAll("level")).toEqual(["error", "critical"]);
  expect(p.get("host")).toBe("risweb");
  expect(p.get("project")).toBe("ris");
  expect(p.get("q")).toBe("boom");
  expect(p.get("limit")).toBe("500");
});

test("regex is sent only as 1 and omitted when off", () => {
  expect(
    toApiParams({ ...base, q: "a.b", regex: true }, now).get("regex"),
  ).toBe("1");
  expect(toApiParams({ ...base, q: "a.b" }, now).has("regex")).toBe(false);
  expect(toApiParams({ ...base, regex: true }, now).has("regex")).toBe(false);
  expect(toApiParams(base, now).has("q")).toBe(false);
  expect(toApiParams(base, now).has("project")).toBe(false);
});

test("a patch applied to the latest search keeps other changes", () => {
  // The debounced text box patches whatever the URL holds when it fires, so a
  // level chosen during the debounce survives.
  const latest = { ...base, levels: ["error"] };
  expect(patchSearch(latest, { q: "boom" })).toEqual({
    ...base,
    levels: ["error"],
    q: "boom",
  });
});

test("stripDefaults leaves only non-default keys", () => {
  expect(stripDefaults({ ...base, host: "" })).toEqual({});
  expect(stripDefaults(base)).toEqual({ host: "risweb" });
  expect(
    stripDefaults({
      ...base,
      project: "ris",
      services: ["web"],
      levels: ["error"],
      q: "x",
      regex: true,
      range: "live",
    }),
  ).toEqual({
    host: "risweb",
    project: "ris",
    services: ["web"],
    levels: ["error"],
    q: "x",
    regex: true,
    range: "live",
  });
  expect(stripDefaults({ ...base, q: "" })).toEqual({ host: "risweb" });
  const custom = stripDefaults({
    ...base,
    range: "custom",
    from: "2026-11-27T08:00:00Z",
    to: "2026-11-27T09:00:00Z",
  });
  expect(custom.from).toBe("2026-11-27T08:00:00Z");
  // What the router writes to the URL still validates back to the same search.
  expect(validateLogsSearch(stripDefaults(base))).toEqual(base);
});

test("outage params cover the last hour with the same filters, one line", () => {
  const p = toOutageParams(
    { ...base, range: "live", project: "ris", services: ["web"], q: "x" },
    now,
  );
  expect(p.get("from")).toBe("2026-11-27T09:00:00.000Z");
  expect(p.get("to")).toBe("2026-11-27T10:00:00.000Z");
  expect(p.get("limit")).toBe("1");
  expect(p.get("host")).toBe("risweb");
  expect(p.getAll("service")).toEqual(["web"]);
});

test("isLabel applies the label rule", () => {
  expect(isLabel("web-1")).toBe(true);
  expect(isLabel("Web")).toBe(false);
  expect(isLabel("a b")).toBe(false);
  expect(isLabel("")).toBe(false);
});

test("logsAround spans five minutes either side of the sample", () => {
  const s = logsAround({
    host: "risweb",
    project: "afraz",
    service: "web",
    time: "2026-11-27T10:00:00Z",
  });
  expect(s).toEqual({
    host: "risweb",
    project: "afraz",
    services: ["web"],
    levels: [],
    regex: false,
    range: "custom",
    from: "2026-11-27T09:55:00.000Z",
    to: "2026-11-27T10:05:00.000Z",
  });
  // The link must survive the Logs route's own validation unchanged.
  expect(validateLogsSearch({ ...s })).toEqual(s as LogsSearch);
});

test("logsAround gives no link for an unusable sample", () => {
  const ok = { host: "h", project: "p", service: "s" };
  expect(logsAround({ ...ok, time: "not a time" })).toBeUndefined();
  expect(logsAround({ ...ok, time: "" })).toBeUndefined();
  expect(
    logsAround({ ...ok, host: "Bad Host", time: "2026-11-27T10:00:00Z" }),
  ).toBeUndefined();
  expect(
    logsAround({
      ...ok,
      service: "",
      project: "",
      time: "2026-11-27T10:00:00Z",
    })?.services,
  ).toEqual([]);
});
