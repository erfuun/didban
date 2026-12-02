import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { ToggleChip } from "../components/ToggleChip";
import { errorsQuery } from "../api/queries";
import type { ErrorStatus } from "../api/types";
import { PageHeader } from "../components/PageHeader";
import { Panel } from "../components/Panel";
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
    <>
      <PageHeader
        title={copy.errorsPage.title}
        actions={
          <div
            role="group"
            aria-label={copy.errorsPage.statusFilter}
            className="chip-group"
          >
            {ERROR_STATUSES.map((st) => (
              <ToggleChip
                key={st}
                pressed={statuses.includes(st)}
                onClick={() => toggle(st)}
              >
                {copy.errorList.statuses[st]}
              </ToggleChip>
            ))}
          </div>
        }
      />
      <PageState query={q} />
      {q.data && (
        <Panel flush>
          <ErrorList errors={q.data} empty={copy.errorsPage.empty} now={now} />
        </Panel>
      )}
    </>
  );
}
