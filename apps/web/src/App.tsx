import { useEffect } from "react";
import { AuthProvider, useAuth, type AuthState } from "./hooks/useAuth";
import { usePath } from "./hooks/usePath";
import AuthPage from "./pages/AuthPage";
import ChangePasswordPage from "./pages/ChangePasswordPage";
import HomePage from "./pages/HomePage";
import PendingPage from "./pages/PendingPage";
import VaultsPage from "./pages/VaultsPage";
import { navigate } from "./services/navigation";
import { strings } from "./strings";

const SIGNED_OUT_PATHS = ["/signin", "/register"];

/**
 * The route guard: where the current auth state may be, given the requested path. Signed out →
 * sign in or register; pending → "Waiting for approval" only; must change password → that step
 * only; active → the owner app.
 */
export function allowedPath(state: AuthState, path: string): string | null {
  if (state.status === "loading") return null;
  if (state.status === "signedOut") return SIGNED_OUT_PATHS.includes(path) ? path : "/signin";
  const { account } = state;
  if (account.status === "pending") return "/pending";
  if (account.mustChangePassword) return "/change-password";
  return ["/signin", "/register", "/pending", "/change-password"].includes(path) ? "/" : path;
}

function OwnerApp() {
  const { state, signOut } = useAuth();
  const path = usePath();
  const target = allowedPath(state, path);

  useEffect(() => {
    if (target && target !== path) navigate(target, { replace: true });
  }, [target, path]);

  if (state.status === "loading" || target !== path) {
    return (
      <main className="flex min-h-screen items-center justify-center">
        <h1 className="text-3xl font-semibold tracking-tight">{strings.appName}</h1>
        <p className="sr-only" role="status">
          {strings.loading}
        </p>
      </main>
    );
  }
  if (state.status === "signedOut") {
    return <AuthPage mode={path === "/register" ? "register" : "signIn"} notice={state.notice} />;
  }
  const onSignOut = () => void signOut();
  if (path === "/pending") return <PendingPage email={state.account.email} onBack={onSignOut} />;
  if (path === "/change-password")
    return <ChangePasswordPage email={state.account.email} onSignOut={onSignOut} />;
  return <VaultsPage email={state.account.email} onSignOut={onSignOut} />;
}

/** Root component. `/v` is the viewer app (no account); everything else is the owner app. */
export default function App() {
  const path = usePath();
  return (
    <div className="min-h-screen bg-stone-50 font-sans text-stone-900 dark:bg-stone-950 dark:text-stone-100">
      {path === "/v" || path.startsWith("/v/") ? (
        <HomePage />
      ) : (
        <AuthProvider lockedNotice={strings.auth.locked}>
          <OwnerApp />
        </AuthProvider>
      )}
    </div>
  );
}
