import { type FormEvent, useState } from "react";
import { Alert, Button, Card, Input } from "@sakaniui/react";
import { api, nextFromSearch } from "../api/client";
import { copy, describeError } from "../copy";
import { queryClient } from "../queryClient";

export function Login() {
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.login(username, password);
      queryClient.clear();
      // A full navigation starts from a clean router and cache with the new session.
      globalThis.location.assign(
        nextFromSearch(globalThis.location.search, globalThis.location.origin),
      );
    } catch (err) {
      setError(describeError(err));
      setPassword("");
      setBusy(false);
    }
  };

  return (
    <main className="login">
      <Card className="login-card">
        <form className="login-form" onSubmit={submit}>
          <h1>{copy.login.title}</h1>
          <Input
            label={copy.login.username}
            name="username"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
          />
          <Input
            label={copy.login.password}
            name="password"
            type="password"
            autoComplete="current-password"
            // The username is prefilled, so the password is the only thing left to type.
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
          {error && <Alert color="danger" description={error} />}
          <Button
            type="submit"
            variant="primary"
            loading={busy}
            disabled={busy}
          >
            {busy ? copy.login.submitting : copy.login.submit}
          </Button>
        </form>
      </Card>
    </main>
  );
}
