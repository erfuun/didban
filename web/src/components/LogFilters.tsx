import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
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
      <label>
        {copy.logs.from}
        <input
          type="datetime-local"
          value={from}
          onChange={(e) => setFrom(e.target.value)}
        />
      </label>
      <label>
        {copy.logs.to}
        <input
          type="datetime-local"
          value={to}
          onChange={(e) => setTo(e.target.value)}
        />
      </label>
      <button type="button" className="btn" onClick={apply}>
        {copy.logs.apply}
      </button>
      {bad && (
        <p role="alert" className="form-error">
          {copy.logs.badRange}
        </p>
      )}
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
    return [...names].sort();
  })();
  const toggle = (list: string[], v: string) =>
    list.includes(v) ? list.filter((x) => x !== v) : [...list, v];

  const m = copy.logs;
  return (
    <form
      className="filter-bar card"
      aria-label={m.filters}
      onSubmit={(e) => e.preventDefault()}
    >
      <div className="filter-row">
        <label>
          {m.host}
          <select
            value={search.host}
            onChange={(e) =>
              go({ host: e.target.value, project: undefined, services: [] })
            }
          >
            {[...new Set([search.host, ...hostNames])].map((h) => (
              <option key={h} value={h}>
                {h}
              </option>
            ))}
          </select>
        </label>
        <label>
          {m.app}
          <select
            value={search.project ?? ""}
            onChange={(e) =>
              go({ project: e.target.value || undefined, services: [] })
            }
          >
            <option value="">{m.allApps}</option>
            {search.project &&
              !projects.some((p) => p.id === search.project) && (
                <option value={search.project}>{search.project}</option>
              )}
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </label>
        <fieldset className="check-list">
          <legend>{m.services}</legend>
          {serviceNames.length === 0 && (
            <span className="muted">{m.noServices}</span>
          )}
          {serviceNames.map((name) => (
            <label key={name} className="check">
              <input
                type="checkbox"
                checked={search.services.includes(name)}
                onChange={() => go({ services: toggle(search.services, name) })}
              />
              <bdi className="mono">{name}</bdi>
            </label>
          ))}
        </fieldset>
      </div>
      <div className="filter-row">
        <div role="group" aria-label={m.levels} className="chip-group">
          {LEVELS.map((l) => (
            <button
              key={l}
              type="button"
              className="chip-toggle"
              aria-pressed={search.levels.includes(l)}
              onClick={() => go({ levels: toggle(search.levels, l) })}
            >
              {m.levelNames[l]}
            </button>
          ))}
        </div>
        <label className="grow">
          {m.search}
          <input
            type="search"
            data-search
            value={text}
            maxLength={MAX_TEXT}
            placeholder={m.searchPlaceholder}
            onChange={(e) => onText(e.target.value)}
          />
        </label>
        <label className="check" title={m.regexHint}>
          <input
            type="checkbox"
            checked={search.regex}
            onChange={(e) => go({ regex: e.target.checked })}
          />
          {m.regex}
        </label>
      </div>
      <div className="filter-row">
        <div role="group" aria-label={m.range} className="chip-group">
          {RANGES.map((r) => (
            <button
              key={r}
              type="button"
              className="chip-toggle"
              aria-pressed={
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
            </button>
          ))}
        </div>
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
