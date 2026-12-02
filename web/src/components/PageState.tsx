import type { UseQueryResult } from "@tanstack/react-query";
import { Alert, Skeleton } from "@sakaniui/react";
import { copy, describeError } from "../copy";

/**
 * Loading, error and stale-refresh notices for a query. Renders nothing when the
 * data is present and current; pages show their content only when `data` exists.
 */
export function PageState({ query }: { query: UseQueryResult<unknown> }) {
  if (query.isError) {
    const reason = describeError(query.error);
    return (
      <Alert
        color="danger"
        description={query.data ? copy.load.refreshFailed(reason) : reason}
      />
    );
  }
  if (query.isPending) {
    return (
      <div role="status" aria-label={copy.load.loading} className="skeletons">
        <div className="kpis">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} variant="rect" height={104} />
          ))}
        </div>
        <Skeleton variant="rect" height={260} />
      </div>
    );
  }
  return null;
}
