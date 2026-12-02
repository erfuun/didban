import { expect, test } from "bun:test";
import { groupFrames, splitTraceback } from "./traceback";

// Format-derived from Django's and Python's documented output, not a real
// sample (ruling R4): replace it once the operator supplies one.
const fixtureAfraz500 = `2026-11-27 10:05:09,123 ERROR django.request Internal Server Error: /cartable/inbox/
Traceback (most recent call last):
  File "/usr/local/lib/python3.12/site-packages/django/core/handlers/exception.py", line 55, in inner
    response = get_response(request)
               ^^^^^^^^^^^^^^^^^^^^^
  File "/usr/local/lib/python3.12/site-packages/django/core/handlers/base.py", line 197, in _get_response
    response = wrapped_callback(request, *callback_args, **callback_kwargs)
  File "/app/apps/cartable/views.py", line 42, in inbox
    scope = request.session["org_unit"]
  File "/usr/local/lib/python3.12/site-packages/django/contrib/sessions/backends/base.py", line 53, in __getitem__
    return self._session[key]
KeyError: 'org_unit'
`;

test("splitTraceback marks app frames", () => {
  const t = splitTraceback(fixtureAfraz500);
  expect(t.exception).toBe("KeyError: 'org_unit'");
  expect(t.frames.filter((f) => f.app).at(-1)?.fn).toBe("inbox");
  expect(t.frames).toHaveLength(4);
  expect(t.frames.map((f) => f.app)).toEqual([false, false, true, false]);
  expect(t.frames[2]).toEqual({
    file: "/app/apps/cartable/views.py",
    line: 42,
    fn: "inbox",
    code: 'scope = request.session["org_unit"]',
    app: true,
  });
  expect(t.frames[0]?.code).toBe("response = get_response(request)");
  expect(t.header).toContain("Internal Server Error");
});

test("splitTraceback tolerates non-traceback text", () => {
  expect(splitTraceback("plain")).toEqual({
    header: "plain",
    frames: [],
    exception: "",
  });
  expect(splitTraceback("").frames).toEqual([]);
});

test("app means under /app/ and outside site-packages", () => {
  const t = splitTraceback(
    [
      "Traceback (most recent call last):",
      '  File "/app/.venv/lib/python3.12/site-packages/x.py", line 1, in a',
      '  File "/opt/other/y.py", line 2, in b',
      '  File "/app/z.py", line 3, in <module>',
      "ValueError: bad",
    ].join("\n"),
  );
  expect(t.frames.map((f) => f.app)).toEqual([false, false, true]);
  expect(t.frames[2]?.code).toBeUndefined();
});

test("a chained traceback keeps the last one's frames and the rest in the header", () => {
  const t = splitTraceback(
    [
      "Traceback (most recent call last):",
      '  File "/app/a.py", line 1, in first',
      "KeyError: 'k'",
      "",
      "During handling of the above exception, another exception occurred:",
      "",
      "Traceback (most recent call last):",
      '  File "/app/b.py", line 2, in second',
      "RuntimeError: boom",
    ].join("\n"),
  );
  expect(t.frames.map((f) => f.fn)).toEqual(["second"]);
  expect(t.exception).toBe("RuntimeError: boom");
  expect(t.header).toContain("KeyError: 'k'");
  expect(t.header).toContain("During handling");
});

test("the exception is the first non-indented line after the last frame", () => {
  const t = splitTraceback(
    [
      "Traceback (most recent call last):",
      '  File "/app/a.py", line 1, in f',
      "    cur.execute(sql)",
      "psycopg.errors.UndefinedTable: relation missing",
      "LINE 1: SELECT 1",
      "        ^",
    ].join("\n"),
  );
  expect(t.exception).toBe("psycopg.errors.UndefinedTable: relation missing");
});

test("CRLF line endings parse like LF", () => {
  const t = splitTraceback(fixtureAfraz500.replaceAll("\n", "\r\n"));
  expect(t.exception).toBe("KeyError: 'org_unit'");
  expect(t.frames).toHaveLength(4);
});

test("groupFrames collapses runs of library frames", () => {
  const t = splitTraceback(fixtureAfraz500);
  const g = groupFrames(t.frames);
  expect(g.map((x) => x.kind)).toEqual(["library", "app", "library"]);
  const first = g[0];
  expect(first?.kind === "library" && first.frames.length).toBe(2);
  expect(groupFrames([])).toEqual([]);
});

test("a truncated traceback has no exception", () => {
  const t = splitTraceback(
    [
      "Traceback (most recent call last):",
      '  File "/app/a.py", line 1, in f',
      "    run()",
    ].join("\n"),
  );
  expect(t.frames).toHaveLength(1);
  expect(t.exception).toBe("");
});
