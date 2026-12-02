import type { UseQueryResult } from "@tanstack/react-query";
import { copy, describeError } from "../copy";

/**
 * Loading, error and stale-refresh notices for a query. Renders nothing when the
 * data is present and current; pages show their content only when `data` exists.
 */
export function PageState({ query }: { query: UseQueryResult<unknown> }) {
  if (query.isError) {
    const reason = describeError(query.error);
    return (
      <p role="alert" className="form-error">
        {query.data ? copy.load.refreshFailed(reason) : reason}
      </p>
    );
  }
  if (query.isPending) {
    return (
      <p role="status" className="muted">
        {copy.load.loading}
      </p>
    );
  }
  return null;
}
