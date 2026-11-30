import { useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { TextField } from "../components/TextField";
import { useAuth } from "../hooks/useAuth";
import { useInstanceConfig } from "../hooks/useInstanceConfig";
import { MIN_PASSWORD_LENGTH } from "../services/account";
import { ssoStartPath } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { navigate } from "../services/navigation";
import { errorMessage, strings } from "../strings";

type Mode = "signIn" | "register";

/** The callback's outcome marker (`/signin?sso=failed|limited`), read once and removed from the address. */
function takeSsoNotice(): string {
  const params = new URLSearchParams(window.location.search);
  const sso = params.get("sso");
  if (!sso) return "";
  window.history.replaceState(window.history.state, "", window.location.pathname);
  return sso === "limited" ? strings.auth.ssoLimited : strings.auth.ssoFailed;
}

interface AuthPageProps {
  mode: Mode;
  /** A message to show above the form (e.g. "sign in again to unlock"). */
  notice?: string;
}

/** Sign in / Register (mockup tab "Sign in"): two tabs, one form, the "cannot be recovered" notice. */
export default function AuthPage({ mode, notice }: AuthPageProps) {
  const { signIn, register } = useAuth();
  const config = useInstanceConfig();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const [error, setError] = useState(takeSsoNotice);
  const [busy, setBusy] = useState(false);
  const panelId = useId();
  const signInTab = useRef<HTMLButtonElement>(null);
  const registerTab = useRef<HTMLButtonElement>(null);
  const registering = mode === "register";

  const select = (next: Mode, focus: boolean) => {
    setError("");
    navigate(next === "register" ? "/register" : "/signin", { replace: true });
    if (focus) (next === "register" ? registerTab : signInTab).current?.focus();
  };

  const onTabKey = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) {
      event.preventDefault();
      const next: Mode =
        event.key === "Home"
          ? "signIn"
          : event.key === "End"
            ? "register"
            : registering
              ? "signIn"
              : "register";
      select(next, true);
    }
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    if (registering) {
      if (password.length < MIN_PASSWORD_LENGTH)
        return setError(strings.auth.passwordTooShort(MIN_PASSWORD_LENGTH));
      if (password !== repeat) return setError(strings.auth.passwordsDiffer);
    }
    setBusy(true);
    try {
      if (registering) await register(email.trim(), password);
      else await signIn(email.trim(), password);
    } catch (caught) {
      setError(errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR"));
      setBusy(false);
    }
  };

  const hint =
    config && !config.hasAccounts
      ? strings.auth.firstAccount
      : config?.autoApprove
        ? ""
        : strings.auth.approvalNeeded;
  const tabClass = (on: boolean) =>
    `flex-1 rounded-md px-2 py-1.5 focus-visible:outline-2 focus-visible:outline-teal-700 dark:focus-visible:outline-teal-400 ${
      on
        ? "bg-white font-semibold text-stone-900 shadow-sm dark:bg-stone-900 dark:text-stone-100"
        : "text-stone-600 dark:text-stone-300"
    }`;

  return (
    <main className="mx-auto max-w-sm px-5 pt-16 pb-16">
      <h1 className="mb-6 text-center text-3xl font-semibold tracking-tight">{strings.appName}</h1>
      <div className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900">
        {notice && <p className="mb-3 text-sm text-stone-700 dark:text-stone-200">{notice}</p>}
        <div
          role="tablist"
          aria-label={strings.auth.tabsLabel}
          className="mb-4 flex gap-1 rounded-lg bg-stone-100 p-[3px] dark:bg-stone-800"
        >
          <button
            ref={signInTab}
            type="button"
            role="tab"
            id={`${panelId}-in`}
            aria-selected={!registering}
            aria-controls={panelId}
            tabIndex={registering ? -1 : 0}
            className={tabClass(!registering)}
            onClick={() => select("signIn", false)}
            onKeyDown={onTabKey}
          >
            {strings.auth.signInTab}
          </button>
          <button
            ref={registerTab}
            type="button"
            role="tab"
            id={`${panelId}-up`}
            aria-selected={registering}
            aria-controls={panelId}
            tabIndex={registering ? 0 : -1}
            className={tabClass(registering)}
            onClick={() => select("register", false)}
            onKeyDown={onTabKey}
          >
            {strings.auth.registerTab}
          </button>
        </div>
        <form
          id={panelId}
          role="tabpanel"
          aria-labelledby={`${panelId}-${registering ? "up" : "in"}`}
          onSubmit={submit}
        >
          <TextField
            id="auth-email"
            label={strings.auth.email}
            type="email"
            autoComplete="username"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
          <TextField
            id="auth-password"
            label={strings.auth.password}
            type="password"
            autoComplete={registering ? "new-password" : "current-password"}
            required
            minLength={registering ? MIN_PASSWORD_LENGTH : undefined}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          {registering && (
            <>
              <TextField
                id="auth-repeat"
                label={strings.auth.repeatPassword}
                type="password"
                autoComplete="new-password"
                required
                value={repeat}
                onChange={(e) => setRepeat(e.target.value)}
              />
              <p className="mb-3 text-sm text-stone-600 dark:text-stone-300">
                {strings.auth.notice} {hint}
              </p>
            </>
          )}
          <FormError message={error} />
          <Button type="submit" variant="primary" wide disabled={busy}>
            {registering
              ? busy
                ? strings.auth.registering
                : strings.auth.register
              : busy
                ? strings.auth.signingIn
                : strings.auth.signIn}
          </Button>
        </form>
        {config && config.ssoProviders.length > 0 && (
          <>
            <div
              aria-hidden="true"
              className="my-3.5 flex items-center gap-2.5 text-xs text-stone-600 before:h-px before:flex-1 before:bg-stone-200 after:h-px after:flex-1 after:bg-stone-200 dark:text-stone-300 dark:before:bg-stone-700 dark:after:bg-stone-700"
            >
              {strings.auth.or}
            </div>
            <ul className="grid gap-2">
              {config.ssoProviders.map((provider) => (
                <li key={provider.id}>
                  <Button
                    type="button"
                    wide
                    disabled={busy}
                    onClick={() => window.location.assign(ssoStartPath(provider.id))}
                  >
                    {strings.auth.continueWith(provider.name)}
                  </Button>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
    </main>
  );
}
