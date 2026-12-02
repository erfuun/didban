import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { errorsQuery } from "../api/queries";
import type { ErrorStatus } from "../api/types";
import { ErrorList } from "../components/ErrorList";
import { PageState } from "../components/PageState";
import { copy } from "../copy";
import { useNow } from "../hooks";
import {
  ERROR_STATUSES,
  effectiveStatuses,
  toggleStatus,
} from "../routeSearch";

export function ErrorsPage() {
  const search = useSearch({ from: "/shell/errors" });
  const navigate = useNavigate();
  const statuses = effectiveStatuses(search);
  const q = useQuery(errorsQuery(statuses));
  const now = useNow(30_000);
  const toggle = (st: ErrorStatus) =>
    void navigate({
      to: "/errors",
      search: { status: toggleStatus(statuses, st) },
    });
  return (
    <section>
      <h1>{copy.errorsPage.title}</h1>
      <div
        role="group"
        aria-label={copy.errorsPage.statusFilter}
        className="chip-group"
      >
        {ERROR_STATUSES.map((st) => (
          <button
            key={st}
            type="button"
            className="chip-toggle"
            aria-pressed={statuses.includes(st)}
            onClick={() => toggle(st)}
          >
            {copy.errorList.statuses[st]}
          </button>
        ))}
      </div>
      <PageState query={q} />
      {q.data && (
        <ErrorList errors={q.data} empty={copy.errorsPage.empty} now={now} />
      )}
    </section>
  );
}
