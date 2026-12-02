import { Link } from "@tanstack/react-router";
import type { HostView, ServiceView } from "../api/types";
import { copy } from "../copy";
import { type DisplayStatus, displayLabel } from "../status";

/** Colour alone is not enough, so each state also has a shape (see styles.css). */
export function StatusDot({
  service,
  shown,
  host,
}: {
  service: ServiceView;
  shown: DisplayStatus;
  host: HostView | undefined;
}) {
  const label = displayLabel(service, shown, host);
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

/** A service as a small link: status shape plus its name, so it reads without colour. */
export function ServicePill({
  service,
  shown,
  host,
}: {
  service: ServiceView;
  shown: DisplayStatus;
  host: HostView | undefined;
}) {
  const label = displayLabel(service, shown, host);
  return (
    <Link
      to="/apps/$project/$service"
      params={{ project: service.project, service: service.service }}
      className="svc-pill"
      title={copy.status.dotTitle(service.service, label)}
      aria-label={copy.status.dotLabel(service.service, label)}
    >
      <span className={`sdot sdot-${shown}`} aria-hidden="true" />
      <bdi className="mono">{service.service}</bdi>
    </Link>
  );
}
