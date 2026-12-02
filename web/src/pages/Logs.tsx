import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect } from "react";
import { overviewQuery } from "../api/queries";
import { PageHeader } from "../components/PageHeader";
import { FilterBar } from "../components/LogFilters";
import { LogView } from "../components/LogView";
import { copy } from "../copy";

export function LogsPage() {
  const search = useSearch({ from: "/shell/logs" });
  const navigate = useNavigate();
  const overview = useQuery(overviewQuery);
  const first = overview.data?.hosts[0]?.name;

  // validateSearch cannot know the hosts, so the first one is filled in here.
  useEffect(() => {
    if (search.host === "" && first)
      void navigate({
        to: "/logs",
        search: { ...search, host: first },
        replace: true,
      });
  }, [search, first, navigate]);

  return (
    <>
      <PageHeader title={copy.logs.title} />
      <FilterBar search={search} />
      {search.host === "" &&
        (overview.data && !first ? (
          <p className="muted">{copy.logs.noHosts}</p>
        ) : (
          <p role="status" className="muted">
            {copy.logs.pickingHost}
          </p>
        ))}
      <LogView search={search} />
    </>
  );
}
