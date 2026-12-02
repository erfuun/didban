import { Alert, Button, Checkbox, Input, Switch, Textarea } from "@sakaniui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { ApiError, clearMe } from "../api/client";
import {
  changePassword,
  saveTelegram,
  saveThresholds,
  settingsQuery,
  testTelegram,
} from "../api/queries";
import type { SettingsResult, TelegramTest, Thresholds } from "../api/types";
import { PageHeader } from "../components/PageHeader";
import { PageState } from "../components/PageState";
import { Panel } from "../components/Panel";
import { copy, describeError } from "../copy";
import { queryClient } from "../queryClient";
import {
  THRESHOLD_FIELDS,
  fieldProblem,
  formatIgnore,
  parseIgnore,
  validIgnoreEntry,
} from "../alerts";

const s = copy.settings;

function TelegramForm({ data }: { data: SettingsResult }) {
  const client = useQueryClient();
  const saved = data.telegram;
  const [enabled, setEnabled] = useState(saved.enabled);
  const [apiBase, setApiBase] = useState(saved.apiBase);
  const [proxy, setProxy] = useState(saved.proxyUrl);
  const [proxyTouched, setProxyTouched] = useState(false);
  const [token, setToken] = useState("");
  const [clearToken, setClearToken] = useState(false);
  const [chatId, setChatId] = useState(saved.chatId);
  const [threadId, setThreadId] = useState(String(saved.threadId));
  const [test, setTest] = useState<TelegramTest | undefined>();

  const thread = Number(threadId);
  const threadBad = threadId.trim() === "" || !Number.isInteger(thread) || thread < 0;
  const dirty =
    enabled !== saved.enabled ||
    apiBase !== saved.apiBase ||
    proxyTouched ||
    token !== "" ||
    clearToken ||
    chatId !== saved.chatId ||
    threadId !== String(saved.threadId);

  const save = useMutation({
    mutationFn: () =>
      saveTelegram({
        enabled,
        apiBase: apiBase.trim(),
        proxyUrl: proxyTouched ? proxy.trim() : null,
        token: clearToken ? "" : token.trim() === "" ? null : token.trim(),
        chatId: chatId.trim(),
        threadId: thread,
      }),
    onSuccess: async () => {
      setToken("");
      setClearToken(false);
      setProxyTouched(false);
      setTest(undefined);
      await client.invalidateQueries({ queryKey: ["settings"] });
      await client.invalidateQueries({ queryKey: ["alerts"] });
    },
  });
  const sendTest = useMutation({ mutationFn: testTelegram, onSuccess: setTest });

  return (
    <Panel title={s.telegram} hint={s.telegramHint}>
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (!threadBad) save.mutate();
        }}
      >
        <Switch label={s.enabled} checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        <Input
          label={s.token}
          type="password"
          autoComplete="off"
          value={token}
          disabled={clearToken}
          placeholder={saved.tokenSet ? "••••••••" : ""}
          description={saved.tokenSet ? s.tokenSaved : s.tokenHint}
          onChange={(e) => setToken(e.target.value)}
        />
        {saved.tokenSet && (
          <Checkbox
            label={s.tokenClear}
            checked={clearToken}
            onChange={(e) => setClearToken(e.target.checked)}
          />
        )}
        <Input label={s.chatId} value={chatId} description={s.chatHint} onChange={(e) => setChatId(e.target.value)} />
        <Input
          label={s.threadId}
          inputMode="numeric"
          value={threadId}
          description={s.threadHint}
          error={threadBad ? s.needWhole : undefined}
          onChange={(e) => setThreadId(e.target.value)}
        />
        <Input label={s.apiBase} value={apiBase} description={s.apiBaseHint} onChange={(e) => setApiBase(e.target.value)} />
        <Input
          label={s.proxy}
          value={proxy}
          autoComplete="off"
          description={saved.proxyAuth && !proxyTouched ? s.proxySaved : s.proxyHint}
          onChange={(e) => {
            setProxy(e.target.value);
            setProxyTouched(true);
          }}
        />
        {!data.linksEnabled && <Alert color="info" description={s.noLinks} />}
        {save.isError && (
          <p role="alert" className="form-error">
            {describeError(save.error)}
          </p>
        )}
        {save.isSuccess && !dirty && <p className="form-ok">{s.saved}</p>}
        <div className="form-actions">
          <Button type="submit" disabled={!dirty || threadBad || save.isPending}>
            {save.isPending ? copy.alerts.saving : s.save}
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={dirty || sendTest.isPending || !saved.tokenSet || !saved.chatId}
            onClick={() => sendTest.mutate()}
          >
            {sendTest.isPending ? s.testing : s.sendTest}
          </Button>
          <span className="muted">{s.testHint}</span>
        </div>
        {sendTest.isError && (
          <p role="alert" className="form-error">
            {describeError(sendTest.error)}
          </p>
        )}
        {test && (
          <p role="status" className={test.ok ? "form-ok" : "form-error"}>
            {test.ok ? s.testOk(test.path) : s.testFailed(test.path, test.error)}
          </p>
        )}
      </form>
    </Panel>
  );
}

function ThresholdsForm({ data }: { data: SettingsResult }) {
  const client = useQueryClient();
  const toForm = (t: Thresholds) =>
    Object.fromEntries(THRESHOLD_FIELDS.map((f) => [f.key, String(t[f.key])]));
  const [values, setValues] = useState<Record<string, string>>(() => toForm(data.thresholds));
  const [ignore, setIgnore] = useState(() => formatIgnore(data.thresholds.ignoreServices));

  const problems = Object.fromEntries(
    THRESHOLD_FIELDS.map((f) => [f.key, fieldProblem(f, values[f.key] ?? "")]),
  );
  const ignoreList = parseIgnore(ignore);
  const badEntry = ignoreList.find((e) => !validIgnoreEntry(e));
  const invalid = Object.values(problems).some(Boolean) || badEntry !== undefined;

  const save = useMutation({
    mutationFn: () =>
      saveThresholds({
        ...data.thresholds,
        ...Object.fromEntries(THRESHOLD_FIELDS.map((f) => [f.key, Number(values[f.key])])),
        ignoreServices: ignoreList,
      } as Thresholds),
    onSuccess: () => client.invalidateQueries({ queryKey: ["settings"] }),
  });

  return (
    <Panel title={s.thresholds} hint={s.thresholdsHint}>
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (!invalid) save.mutate();
        }}
      >
        <div className="threshold-grid">
          {THRESHOLD_FIELDS.map((f) => {
            const [label, unit] = s.fields[f.key] ?? [f.key, ""];
            return (
              <Input
                key={f.key}
                label={label}
                inputMode="decimal"
                value={values[f.key] ?? ""}
                description={unit}
                error={problems[f.key]}
                onChange={(e) => setValues((v) => ({ ...v, [f.key]: e.target.value }))}
              />
            );
          })}
        </div>
        <Textarea
          label={s.ignore}
          rows={3}
          value={ignore}
          description={s.ignoreHint}
          error={badEntry === undefined ? undefined : s.ignoreBad(badEntry)}
          onChange={(e) => setIgnore(e.target.value)}
        />
        {save.isError && (
          <p role="alert" className="form-error">
            {describeError(save.error)}
          </p>
        )}
        {save.isSuccess && <p className="form-ok">{s.saved}</p>}
        <div className="form-actions">
          <Button type="submit" disabled={invalid || save.isPending}>
            {save.isPending ? copy.alerts.saving : s.save}
          </Button>
          <Button
            type="button"
            variant="outline"
            onClick={() => {
              setValues(toForm(data.defaults));
              setIgnore(formatIgnore(data.defaults.ignoreServices));
            }}
          >
            {s.resetDefaults}
          </Button>
        </div>
      </form>
    </Panel>
  );
}

function PasswordForm() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [repeat, setRepeat] = useState("");
  const tooShort = next !== "" && [...next].length < 12;
  const mismatch = repeat !== "" && repeat !== next;
  const same = next !== "" && next === current;
  const ready = current !== "" && next !== "" && !tooShort && !mismatch && !same;

  const change = useMutation({
    mutationFn: () => changePassword(current, next),
    onSuccess: () => {
      // Every session is gone, this one too: start over at the sign-in page.
      clearMe();
      queryClient.clear();
      globalThis.location.assign("/login");
    },
  });
  const wrong = change.error instanceof ApiError && change.error.code === "invalid_credentials";

  return (
    <Panel title={s.account} hint={s.passwordHint}>
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) change.mutate();
        }}
      >
        <Input label={s.current} type="password" autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} />
        <Input
          label={s.newPassword}
          type="password"
          autoComplete="new-password"
          value={next}
          error={tooShort ? s.passwordShort : same ? s.passwordSame : undefined}
          onChange={(e) => setNext(e.target.value)}
        />
        <Input
          label={s.repeatPassword}
          type="password"
          autoComplete="new-password"
          value={repeat}
          error={mismatch ? s.passwordMismatch : undefined}
          onChange={(e) => setRepeat(e.target.value)}
        />
        {change.isError && (
          <p role="alert" className="form-error">
            {wrong ? s.passwordWrong : describeError(change.error)}
          </p>
        )}
        <div className="form-actions">
          <Button type="submit" disabled={!ready || change.isPending}>
            {s.changePassword}
          </Button>
        </div>
      </form>
    </Panel>
  );
}

export function SettingsPage() {
  const q = useQuery(settingsQuery);
  return (
    <>
      <PageHeader title={s.title} />
      <PageState query={q} />
      {q.data && (
        <>
          <TelegramForm data={q.data} />
          <ThresholdsForm data={q.data} />
          <PasswordForm />
        </>
      )}
    </>
  );
}
