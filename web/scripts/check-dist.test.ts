import { expect, test } from "bun:test";
import { distViolations } from "./check-dist";

test("accepts external scripts and stylesheets", () => {
  const html =
    '<!doctype html><link rel="stylesheet" href="./assets/a-1.css"><script type="module" src="./assets/a-1.js"></script>';
  expect(distViolations(html)).toEqual([]);
});

test("rejects inline script, style and handlers", () => {
  expect(distViolations("<script>alert(1)</script>")).toHaveLength(1);
  expect(distViolations('<script type="module">x()</script>')).toHaveLength(1);
  expect(distViolations("<style>a{}</style>")).toHaveLength(1);
  expect(distViolations('<p style="color:red">x</p>')).toHaveLength(1);
  expect(distViolations('<button onclick="go()">x</button>')).toHaveLength(1);
});
