import { expect, test } from "bun:test";
import {
  bundleViolations,
  distViolations,
  layoutViolations,
} from "./check-dist";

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

test("layout allows only index.html, .gitkeep and assets/", () => {
  expect(
    layoutViolations([
      "index.html",
      ".gitkeep",
      "assets/a-1.js",
      "assets\\c-2.css",
    ]),
  ).toEqual([]);
  expect(
    layoutViolations(["chunk-1.js", "assets/ok.js", "sub/index.html"]),
  ).toEqual([
    "chunk-1.js is outside assets/",
    "sub/index.html is outside assets/",
  ]);
});

test("rejects a bundle built in React development mode", () => {
  expect(bundleViolations("a.js", "x=1;Download the React DevTools y")).toEqual(
    ["a.js contains a React development build"],
  );
  expect(bundleViolations("a.js", "react-dom.development.js")).toHaveLength(1);
  expect(bundleViolations("a.js", "var a=1")).toEqual([]);
});
