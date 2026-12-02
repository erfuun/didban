// Post-build gate: the hub's CSP (script-src 'self'; style-src 'self') blocks
// inline code, so the built index.html must contain none, and every built
// file except index.html must sit under assets/.
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

/** Returns one message per inline script, style element, style attribute or event handler. */
export function distViolations(html: string): string[] {
  const out: string[] = [];
  for (const m of html.matchAll(/<script\b([^>]*)>/gi)) {
    if (!/\bsrc\s*=/i.test(m[1] ?? "")) out.push("inline <script>");
  }
  if (/<style\b/i.test(html)) out.push("<style> element");
  if (/<[a-z][^>]*\sstyle\s*=/i.test(html)) out.push("style attribute");
  if (/<[a-z][^>]*\son[a-z]+\s*=/i.test(html)) out.push("inline event handler");
  return out;
}

function walk(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)],
  );
}

/** Files outside assets/ other than index.html and .gitkeep, which the hub would not cache immutably. */
export function layoutViolations(files: string[]): string[] {
  return files
    .map((f) => f.replaceAll("\\", "/"))
    .filter(
      (f) => f !== "index.html" && f !== ".gitkeep" && !f.startsWith("assets/"),
    )
    .map((f) => `${f} is outside assets/`);
}

if (import.meta.main) {
  const dist = fileURLToPath(new URL("../dist", import.meta.url));
  const problems = [
    ...distViolations(readFileSync(join(dist, "index.html"), "utf8")),
    ...layoutViolations(walk(dist).map((f) => relative(dist, f))),
  ];
  if (problems.length > 0) {
    console.error(`dist check failed:\n- ${problems.join("\n- ")}`);
    process.exit(1);
  }
  console.log("dist check ok");
}
