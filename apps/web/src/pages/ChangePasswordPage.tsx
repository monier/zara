import { useState, type FormEvent } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { TextField } from "../components/TextField";
import { useAuth } from "../hooks/useAuth";
import { MIN_PASSWORD_LENGTH } from "../services/account";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";

/** The forced password change of an account flagged mustChangePassword, before anything else. */
export default function ChangePasswordPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const { changePassword } = useAuth();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [repeat, setRepeat] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    if (next.length < MIN_PASSWORD_LENGTH)
      return setError(strings.auth.passwordTooShort(MIN_PASSWORD_LENGTH));
    if (next !== repeat) return setError(strings.auth.passwordsDiffer);
    setBusy(true);
    try {
      await changePassword(current, next);
    } catch (caught) {
      setError(errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR"));
      setBusy(false);
    }
  };

  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-sm px-5 pt-16 pb-16">
        <div className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900">
          <h1 className="mb-1 text-xl font-semibold tracking-tight">
            {strings.changePassword.title}
          </h1>
          <p className="mb-4 text-sm text-stone-600 dark:text-stone-300">
            {strings.changePassword.body}
          </p>
          <form onSubmit={submit}>
            <TextField
              id="cp-current"
              label={strings.changePassword.current}
              type="password"
              autoComplete="current-password"
              required
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
            <TextField
              id="cp-next"
              label={strings.changePassword.next}
              type="password"
              autoComplete="new-password"
              required
              minLength={MIN_PASSWORD_LENGTH}
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
            <TextField
              id="cp-repeat"
              label={strings.changePassword.repeat}
              type="password"
              autoComplete="new-password"
              required
              value={repeat}
              onChange={(e) => setRepeat(e.target.value)}
            />
            <FormError message={error} />
            <Button type="submit" variant="primary" wide disabled={busy}>
              {busy ? strings.changePassword.submitting : strings.changePassword.submit}
            </Button>
          </form>
        </div>
      </main>
    </>
  );
}
