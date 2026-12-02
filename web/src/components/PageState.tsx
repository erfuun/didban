import type { UseQueryResult } from "@tanstack/react-query";
import { Alert, Spinner } from "@sakaniui/react";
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
      <Spinner label={copy.load.loading} />
    );
  }
  return null;
}
