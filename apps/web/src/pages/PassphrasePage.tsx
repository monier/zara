import { useState, type FormEvent } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { TextField } from "../components/TextField";
import { useAuth } from "../hooks/useAuth";
import { MIN_PASSWORD_LENGTH, WrongPassphraseError, needsPassphrase } from "../services/account";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";

/**
 * The encryption passphrase of a single sign-on account (mockup tab "SSO unlock", assumption A-5).
 * Set once after the first approved sign-in; entered once per browser after that. It never leaves
 * this device: a wrong passphrase is detected here, when the account key fails to unwrap.
 */
export default function PassphrasePage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const { setPassphrase, unlock } = useAuth();
  const setting = needsPassphrase(account);
  const [passphrase, setValue] = useState("");
  const [repeat, setRepeat] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    if (setting) {
      if (passphrase.length < MIN_PASSWORD_LENGTH)
        return setError(strings.passphrase.tooShort(MIN_PASSWORD_LENGTH));
      if (passphrase !== repeat) return setError(strings.passphrase.differ);
    }
    setBusy(true);
    try {
      if (setting) await setPassphrase(passphrase);
      else await unlock(passphrase);
    } catch (caught) {
      setError(
        caught instanceof WrongPassphraseError
          ? strings.passphrase.wrong
          : errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR"),
      );
      setBusy(false);
    }
  };

  return (
    <>
      <AppHeader />
      <main className="mx-auto max-w-sm px-5 pt-16 pb-16">
        <div className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900">
          <h1 className="mb-1 text-xl font-semibold tracking-tight">
            {setting ? strings.passphrase.setTitle : strings.passphrase.unlockTitle}
          </h1>
          <p className="mb-4 text-sm text-stone-600 dark:text-stone-300">
            {setting ? strings.passphrase.setBody : strings.passphrase.unlockBody}
          </p>
          <form onSubmit={submit}>
            <TextField
              id="passphrase"
              label={strings.passphrase.passphrase}
              type="password"
              autoComplete={setting ? "new-password" : "current-password"}
              required
              minLength={setting ? MIN_PASSWORD_LENGTH : undefined}
              autoFocus
              value={passphrase}
              onChange={(e) => setValue(e.target.value)}
            />
            {setting && (
              <TextField
                id="passphrase-repeat"
                label={strings.passphrase.repeat}
                type="password"
                autoComplete="new-password"
                required
                value={repeat}
                onChange={(e) => setRepeat(e.target.value)}
              />
            )}
            <FormError message={error} />
            <Button type="submit" variant="primary" wide disabled={busy}>
              {setting
                ? busy
                  ? strings.passphrase.setting
                  : strings.passphrase.set
                : busy
                  ? strings.passphrase.unlocking
                  : strings.passphrase.unlock}
            </Button>
          </form>
          <p className="mt-3 mb-0 text-sm text-stone-600 dark:text-stone-300">
            {strings.passphrase.once}
          </p>
          <div className="mt-3 text-right">
            <Button type="button" variant="ghost" onClick={onSignOut}>
              {strings.passphrase.signOut}
            </Button>
          </div>
        </div>
      </main>
    </>
  );
}
