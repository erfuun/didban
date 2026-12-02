import { expect, test } from "bun:test";
import {
  effectiveStatuses,
  stripErrorsDefaults,
  stripHostDefaults,
  toggleStatus,
  validateErrorsSearch,
  validateHostSearch,
} from "./routeSearch";

test("errors search defaults to new and seen and keeps the URL clean", () => {
  expect(validateErrorsSearch({})).toEqual({});
  expect(effectiveStatuses({})).toEqual(["new", "seen"]);
  expect(validateErrorsSearch({ status: ["seen", "new"] })).toEqual({});
  expect(validateErrorsSearch({ status: "bogus" })).toEqual({});
});

test("errors search keeps known statuses in a fixed order, once", () => {
  expect(
    validateErrorsSearch({ status: ["ignored", "new", "new", "x", 3] }),
  ).toEqual({ status: ["new", "ignored"] });
  expect(validateErrorsSearch({ status: "resolved" })).toEqual({
    status: ["resolved"],
  });
});

test("stripErrorsDefaults drops the default selection only", () => {
  expect(stripErrorsDefaults({ status: ["new", "seen"] })).toEqual({});
  expect(stripErrorsDefaults({ status: ["new"] })).toEqual({
    status: ["new"],
  });
});

test("toggleStatus never empties the selection", () => {
  expect(toggleStatus(["new", "seen"], "seen")).toEqual(["new"]);
  expect(toggleStatus(["new"], "new")).toEqual(["new"]);
  expect(toggleStatus(["new"], "resolved")).toEqual(["new", "resolved"]);
});

test("host search accepts the four ranges and strips the default", () => {
  expect(validateHostSearch({})).toEqual({});
  expect(validateHostSearch({ range: "1h" })).toEqual({});
  expect(validateHostSearch({ range: "7d" })).toEqual({ range: "7d" });
  expect(validateHostSearch({ range: "90d" })).toEqual({});
  expect(stripHostDefaults({ range: "1h" })).toEqual({});
  expect(stripHostDefaults({ range: "30d" })).toEqual({ range: "30d" });
});
