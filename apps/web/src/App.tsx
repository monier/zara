import { Suspense, lazy, useEffect } from "react";
import { AuthProvider, useAuth, type AuthState } from "./hooks/useAuth";
import { usePath } from "./hooks/usePath";
import AuthPage from "./pages/AuthPage";
import ChangePasswordPage from "./pages/ChangePasswordPage";
import JobRunPage from "./pages/JobRunPage";
import JobsPage from "./pages/JobsPage";
import PassphrasePage from "./pages/PassphrasePage";
import PendingPage from "./pages/PendingPage";
import SettingsPage from "./pages/SettingsPage";
import UsersPage from "./pages/UsersPage";
import VaultsPage from "./pages/VaultsPage";
import { navigate } from "./services/navigation";
import { Permissions, hasPermission } from "./services/permissions";
import { strings } from "./strings";

/** The vault page carries the editor (Tiptap): its own chunk, loaded when a vault opens. */
const VaultPage = lazy(() => import("./pages/VaultPage"));
/** The viewer app: its own chunk — no editor toolbar, no upload code, no administration. */
const ViewerPage = lazy(() => import("./pages/ViewerPage"));

const VAULT_PATH = /^\/vaults\/([0-9a-f-]{36})$/;
const JOB_RUN_PATH = /^\/jobs\/runs\/([1-9][0-9]{0,17})$/;

function Splash() {
  return (
    <main className="flex min-h-screen items-center justify-center">
      <h1 className="text-3xl font-semibold tracking-tight">{strings.appName}</h1>
      <p className="sr-only" role="status">
        {strings.loading}
      </p>
    </main>
  );
}

const SIGNED_OUT_PATHS = ["/signin", "/register"];
/** The administration: Global-ReadWrite only (the server refuses everyone else as well). */
const ADMIN_PATHS = ["/users", "/settings", "/jobs"];

const isAdminPath = (path: string) => ADMIN_PATHS.includes(path) || JOB_RUN_PATH.test(path);

/**
 * The route guard: where the current auth state may be, given the requested path. Signed out →
 * sign in or register; pending → "Waiting for approval" only; must change password → that step
 * only; a single sign-on account whose key is not in this browser → the passphrase screen; active →
 * the owner app, whose administration needs Global-ReadWrite.
 */
export function allowedPath(state: AuthState, path: string): string | null {
  if (state.status === "loading") return null;
  if (state.status === "signedOut") return SIGNED_OUT_PATHS.includes(path) ? path : "/signin";
  const { account } = state;
  if (account.status === "pending") return "/pending";
  if (account.mustChangePassword) return "/change-password";
  if (state.locked) return "/unlock";
  if (isAdminPath(path) && !hasPermission(account, Permissions.globalReadWrite)) return "/";
  return ["/signin", "/register", "/pending", "/change-password", "/unlock"].includes(path)
    ? "/"
    : path;
}

function OwnerApp() {
  const { state, signOut } = useAuth();
  const path = usePath();
  const target = allowedPath(state, path);

  useEffect(() => {
    if (target && target !== path) navigate(target, { replace: true });
  }, [target, path]);

  if (state.status === "loading" || target !== path) return <Splash />;
  if (state.status === "signedOut") {
    return <AuthPage mode={path === "/register" ? "register" : "signIn"} notice={state.notice} />;
  }
  const onSignOut = () => void signOut();
  if (path === "/pending") return <PendingPage email={state.account.email} onBack={onSignOut} />;
  if (path === "/unlock") return <PassphrasePage account={state.account} onSignOut={onSignOut} />;
  if (path === "/change-password")
    return <ChangePasswordPage account={state.account} onSignOut={onSignOut} />;
  if (path === "/users") return <UsersPage account={state.account} onSignOut={onSignOut} />;
  if (path === "/settings") return <SettingsPage account={state.account} onSignOut={onSignOut} />;
  if (path === "/jobs") return <JobsPage account={state.account} onSignOut={onSignOut} />;
  const run = JOB_RUN_PATH.exec(path);
  if (run) {
    return (
      <JobRunPage key={run[1]} id={Number(run[1])} account={state.account} onSignOut={onSignOut} />
    );
  }
  const vault = VAULT_PATH.exec(path);
  if (vault) {
    return (
      <Suspense fallback={<Splash />}>
        <VaultPage key={vault[1]} id={vault[1]} account={state.account} onSignOut={onSignOut} />
      </Suspense>
    );
  }
  return <VaultsPage account={state.account} onSignOut={onSignOut} />;
}

/** Root component. `/v` is the viewer app (no account); everything else is the owner app. */
export default function App() {
  const path = usePath();
  return (
    <div className="min-h-screen bg-stone-50 font-sans text-stone-900 dark:bg-stone-950 dark:text-stone-100">
      {path === "/v" || path.startsWith("/v/") ? (
        <Suspense fallback={<Splash />}>
          <ViewerPage />
        </Suspense>
      ) : (
        <AuthProvider lockedNotice={strings.auth.locked}>
          <OwnerApp />
        </AuthProvider>
      )}
    </div>
  );
}
