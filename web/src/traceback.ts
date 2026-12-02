// Splits the text of a Python log event into a header, the frames of its last
// traceback and the exception line, so the page can emphasize the app's own code.

export interface Frame {
  file: string;
  line: number;
  fn: string;
  code?: string;
  app: boolean;
}

export interface Traceback {
  header: string;
  frames: Frame[];
  exception: string;
}

const START = /^Traceback \(most recent call last\):\s*$/;
const FRAME = /^\s+File "(.*)", line (\d+)(?:, in (.*))?$/;
// Python 3.11+ underlines the failing expression with carets and tildes.
const MARKER = /^\s*[\^~]+[\^~\s]*$/;

/** The container's own code: under /app/ and not an installed dependency. */
function isApp(file: string): boolean {
  return file.startsWith("/app/") && !file.includes("site-packages");
}

/**
 * A chained traceback ("During handling of the above exception…") holds several
 * blocks; the last one is the failure that surfaced, so its frames are kept and
 * everything before it stays in `header`. Text without a traceback is all header.
 */
export function splitTraceback(text: string): Traceback {
  const lines = text.split(/\r?\n/);
  const start = lines.findLastIndex((l) => START.test(l));
  if (start < 0) return { header: text, frames: [], exception: "" };

  const header = lines.slice(0, start).join("\n").trim();
  const frames: Frame[] = [];
  let exception = "";
  for (let i = start + 1; i < lines.length; i++) {
    const line = lines[i] ?? "";
    const m = FRAME.exec(line);
    if (m) {
      const frame: Frame = {
        file: m[1] ?? "",
        line: Number(m[2]),
        fn: m[3] ?? "",
        app: isApp(m[1] ?? ""),
      };
      const next = lines[i + 1] ?? "";
      if (/^\s+\S/.test(next) && !FRAME.test(next) && !MARKER.test(next)) {
        frame.code = next.trim();
        i++;
      }
      frames.push(frame);
      continue;
    }
    // Source lines and markers are indented; a multi-line exception message may
    // continue past its first line, so only the first one names the exception.
    if (line.trim() === "" || /^\s/.test(line)) continue;
    exception = line.trimEnd();
    break;
  }
  return { header, frames, exception };
}

export type FrameGroup =
  { kind: "app"; frame: Frame } | { kind: "library"; frames: Frame[] };

/** Consecutive library frames become one group; each app frame stands alone. */
export function groupFrames(frames: Frame[]): FrameGroup[] {
  const out: FrameGroup[] = [];
  for (const frame of frames) {
    if (frame.app) {
      out.push({ kind: "app", frame });
      continue;
    }
    const last = out.at(-1);
    if (last?.kind === "library") last.frames.push(frame);
    else out.push({ kind: "library", frames: [frame] });
  }
  return out;
}
