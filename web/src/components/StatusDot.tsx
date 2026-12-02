import { Link } from "@tanstack/react-router";
import type { ServiceView } from "../api/types";
import { copy } from "../copy";
import { type DisplayStatus, displayLabel } from "../status";

/** Colour alone is not enough, so each state also has a shape (see styles.css). */
export function StatusDot({
  service,
  shown,
}: {
  service: ServiceView;
  shown: DisplayStatus;
}) {
  const label = displayLabel(service, shown);
  return (
    <Link
      to="/apps/$project/$service"
      params={{ project: service.project, service: service.service }}
      className={`sdot sdot-${shown}`}
      title={copy.status.dotTitle(service.service, label)}
      aria-label={copy.status.dotLabel(service.service, label)}
    />
  );
}

/** A non-interactive dot for places that already have their own text and link. */
export function StatusMark({ shown }: { shown: DisplayStatus }) {
  return <span className={`sdot sdot-${shown}`} aria-hidden="true" />;
}
