import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { Alert, Button, Checkbox, Input, Select } from "@sakaniui/react";
import { ToggleChip } from "./ToggleChip";
import { overviewQuery } from "../api/queries";
import { copy } from "../copy";
import { isoFromLocalInput, localInputValue } from "../format";
import {
  LEVELS,
  type LogsSearch,
  MAX_TEXT,
  RANGES,
  patchSearch,
  validateLogsSearch,
} from "../logsSearch";

const TEXT_DEBOUNCE_MS = 300;

function CustomRange({
  search,
  onApply,
}: {
  search: LogsSearch;
  onApply: (from: string, to: string) => void;
}) {
  const [from, setFrom] = useState(localInputValue(search.from));
  const [to, setTo] = useState(localInputValue(search.to));
  const [bad, setBad] = useState(false);
  const apply = () => {
    const f = isoFromLocalInput(from);
    const t = isoFromLocalInput(to);
    if (!f || !t || Date.parse(f) >= Date.parse(t)) {
      setBad(true);
      return;
    }
    setBad(false);
    onApply(f, t);
  };
  return (
    <div className="filter-row">
      <Input
        label={copy.logs.from}
        type="datetime-local"
        value={from}
        onChange={(e) => setFrom(e.target.value)}
      />
      <Input
        label={copy.logs.to}
        type="datetime-local"
        value={to}
        onChange={(e) => setTo(e.target.value)}
      />
      <Button variant="outline" onClick={apply}>
        {copy.logs.apply}
      </Button>
      {bad && <Alert color="danger" description={copy.logs.badRange} />}
    </div>
  );
}

export function FilterBar({ search }: { search: LogsSearch }) {
  const navigate = useNavigate();
  const overview = useQuery(overviewQuery);
  const go = (patch: Partial<LogsSearch>) =>
    // Patch the search the URL holds when this runs, not the one this render saw.
    void navigate({
      to: "/logs",
      search: (prev) => patchSearch(validateLogsSearch(prev), patch),
    });

  // The text box navigates after a pause. A change to `q` from anywhere else
  // (back/forward, another control) wins over what is still being typed.
  const [text, setText] = useState(search.q ?? "");
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // The last value this box put in the URL; the echo of it is not an outside change.
  const sent = useRef(search.q ?? "");
  useEffect(() => {
    const q = search.q ?? "";
    if (q === sent.current) return;
    sent.current = q;
    clearTimeout(timer.current);
    timer.current = undefined;
    setText(q);
  }, [search.q]);
  useEffect(() => () => clearTimeout(timer.current), []);
  const onText = (value: string) => {
    setText(value);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      timer.current = undefined;
      sent.current = value;
      go({ q: value || undefined });
    }, TEXT_DEBOUNCE_MS);
  };

  const [customOpen, setCustomOpen] = useState(search.range === "custom");

  const hostNames = overview.data?.hosts.map((h) => h.name) ?? [];
  const onHost = (overview.data?.apps ?? []).filter((a) =>
    a.services.some((s) => s.host === search.host),
  );
  const projects = onHost.map((a) => ({ id: a.project, label: a.label }));
  const serviceNames = (() => {
    const names = new Set<string>(search.services);
    for (const a of onHost) {
      if (search.project && a.project !== search.project) continue;
      for (const s of a.services)
        if (s.host === search.host) names.add(s.service);
    }
    // A systemd unit's logs are a service of this host too, but of no app.
    if (!search.project)
      for (const h of overview.data?.hosts ?? [])
        if (h.name === search.host)
          for (const u of h.units) if (u.logService) names.add(u.logService);
    return [...names].sort();
  })();
  const toggle = (list: string[], v: string) =>
    list.includes(v) ? list.filter((x) => x !== v) : [...list, v];

  const m = copy.logs;
  return (
    <form
      className="filter-bar"
      aria-label={m.filters}
      onSubmit={(e) => e.preventDefault()}
    >
      <div className="filter-row">
        <div className="select-field">
          <Select
            label={m.host}
            value={search.host}
            options={[...new Set([search.host, ...hostNames])].map((h) => ({
              label: h,
              value: h,
            }))}
            onChange={(host) => go({ host, project: undefined, services: [] })}
          />
        </div>
        <div className="select-field">
          <Select
            label={m.app}
            value={search.project ?? ""}
            options={[
              { label: m.allApps, value: "" },
              ...(search.project &&
              !projects.some((p) => p.id === search.project)
                ? [{ label: search.project, value: search.project }]
                : []),
              ...projects.map((p) => ({ label: p.label, value: p.id })),
            ]}
            onChange={(project) =>
              go({ project: project || undefined, services: [] })
            }
          />
        </div>
        <div className="grow">
          <Input
            label={m.search}
            type="search"
            data-search
            value={text}
            maxLength={MAX_TEXT}
            placeholder={m.searchPlaceholder}
            onChange={(e) => onText(e.target.value)}
          />
        </div>
        <span title={m.regexHint}>
          <Checkbox
            label={m.regex}
            checked={search.regex}
            onChange={(e) => go({ regex: e.target.checked })}
          />
        </span>
      </div>
      <div className="filter-row filter-chips">
        <div role="group" aria-label={m.levels} className="chip-group">
          {LEVELS.map((l) => (
            <ToggleChip
              key={l}
              pressed={search.levels.includes(l)}
              onClick={() => go({ levels: toggle(search.levels, l) })}
            >
              {m.levelNames[l]}
            </ToggleChip>
          ))}
        </div>
        <span className="filter-sep" aria-hidden="true" />
        <div role="group" aria-label={m.range} className="chip-group">
          {RANGES.map((r) => (
            <ToggleChip
              key={r}
              pressed={
                r === "custom"
                  ? customOpen || search.range === "custom"
                  : search.range === r
              }
              onClick={() => {
                if (r === "custom") {
                  setCustomOpen(true);
                  return;
                }
                setCustomOpen(false);
                go({ range: r, from: undefined, to: undefined });
              }}
            >
              {m.ranges[r]}
            </ToggleChip>
          ))}
        </div>
      </div>
      <div className="filter-row">
        <fieldset className="check-list">
          <legend>{m.services}</legend>
          {serviceNames.length === 0 && (
            <span className="muted">{m.noServices}</span>
          )}
          {serviceNames.map((name) => (
            <Checkbox
              key={name}
              label={name}
              checked={search.services.includes(name)}
              onChange={() => go({ services: toggle(search.services, name) })}
            />
          ))}
        </fieldset>
      </div>
      {(customOpen || search.range === "custom") && (
        <CustomRange
          key={`${search.from}|${search.to}`}
          search={search}
          onApply={(from, to) => go({ range: "custom", from, to })}
        />
      )}
    </form>
  );
}
