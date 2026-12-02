// Empties dist/ except the tracked .gitkeep, so renamed hashed files never pile up.
import { mkdirSync, readdirSync, rmSync } from "node:fs";
import { fileURLToPath } from "node:url";

const dist = fileURLToPath(new URL("../dist", import.meta.url));
mkdirSync(dist, { recursive: true });
for (const name of readdirSync(dist)) {
  if (name !== ".gitkeep")
    rmSync(`${dist}/${name}`, { recursive: true, force: true });
}
