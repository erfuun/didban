import { Badge, Button } from "@sakaniui/react";
import { useMemo, useState } from "react";
import { copy } from "../copy";
import { type Frame, groupFrames, splitTraceback } from "../traceback";

function FrameItem({ frame }: { frame: Frame }) {
  return (
    <li className={frame.app ? "tb-frame tb-app" : "tb-frame tb-lib"}>
      <div>
        <bdi className="mono">{frame.file}</bdi>
        <span className="muted">
          {" "}
          {copy.traceback.location(frame.line, frame.fn)}
        </span>
        {frame.app && <Badge variant="accent">{copy.traceback.appFrame}</Badge>}
      </div>
      {frame.code && <pre className="tb-code">{frame.code}</pre>}
    </li>
  );
}

function LibraryRun({ frames }: { frames: Frame[] }) {
  const [open, setOpen] = useState(false);
  return (
    <li className="tb-run">
      <Button variant="ghost" size="sm"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        {open
          ? copy.traceback.hideLibraryFrames(frames.length)
          : copy.traceback.libraryFrames(frames.length)}
      </Button>
      {open && (
        <ol className="tb-frames">
          {frames.map((f, i) => (
            <FrameItem key={i} frame={f} />
          ))}
        </ol>
      )}
    </li>
  );
}

/** Rendered as text nodes only: log text is untrusted and the CSP forbids inline styles. */
export function Traceback({ text }: { text: string }) {
  const t = useMemo(() => splitTraceback(text), [text]);
  const groups = useMemo(() => groupFrames(t.frames), [t.frames]);
  return (
    <div className="traceback">
      {t.header && <pre className="tb-header">{t.header}</pre>}
      {groups.length > 0 && (
        <ol className="tb-frames">
          {groups.map((g, i) =>
            g.kind === "app" ? (
              <FrameItem key={i} frame={g.frame} />
            ) : (
              <LibraryRun key={i} frames={g.frames} />
            ),
          )}
        </ol>
      )}
      {t.exception && (
        <p className="tb-exception">
          <span className="tb-label">{copy.traceback.exception}</span>{" "}
          <bdi className="mono">{t.exception}</bdi>
        </p>
      )}
    </div>
  );
}
