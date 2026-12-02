import { type FormEvent, useState } from "react";
import { api, safeNext } from "../api/client";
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
      const next = new URLSearchParams(globalThis.location.search).get("next");
      // A full navigation starts from a clean router and cache with the new session.
      globalThis.location.assign(safeNext(next, globalThis.location.origin));
    } catch (err) {
      setError(describeError(err));
      setPassword("");
      setBusy(false);
    }
  };

  return (
    <main className="login">
      <form className="card login-card" onSubmit={submit}>
        <h1>{copy.login.title}</h1>
        <label>
          <span>{copy.login.username}</span>
          <input
            name="username"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
          />
        </label>
        <label>
          <span>{copy.login.password}</span>
          <input
            name="password"
            type="password"
            autoComplete="current-password"
            // The username is prefilled, so the password is the only thing left to type.
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />
        </label>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        <button type="submit" className="btn btn-primary" disabled={busy}>
          {busy ? copy.login.submitting : copy.login.submit}
        </button>
      </form>
    </main>
  );
}
