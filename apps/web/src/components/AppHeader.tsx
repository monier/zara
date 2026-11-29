import { useEffect, useState } from "react";
import { usePath } from "../hooks/usePath";
import { listUsers } from "../services/api/admin";
import type { Account } from "../services/api/auth";
import { USERS_CHANGED_EVENT } from "../services/admin";
import { Permissions, hasPermission } from "../services/permissions";
import { strings } from "../strings";
import { Button } from "./Button";
import { Link } from "./Link";

interface AppHeaderProps {
  /** The signed-in account; without it only the brand shows. */
  account?: Account;
  onSignOut?: () => void;
}

const tabClass = (current: boolean) =>
  `rounded-md px-2.5 py-1 ${current ? "bg-stone-100 font-semibold dark:bg-stone-800" : "text-stone-700 hover:bg-stone-100 dark:text-stone-300 dark:hover:bg-stone-800"}`;

/** The number of registrations waiting for approval, refreshed on navigation and on changes. */
function usePendingCount(enabled: boolean, path: string): number {
  const [count, setCount] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    let active = true;
    const load = () => {
      listUsers({ status: "pending", take: 1 })
        .then((page) => {
          if (active) setCount(page.page.total);
        })
        .catch(() => undefined);
    };
    load();
    window.addEventListener(USERS_CHANGED_EVENT, load);
    return () => {
      active = false;
      window.removeEventListener(USERS_CHANGED_EVENT, load);
    };
  }, [enabled, path]);
  return enabled ? count : 0;
}

/**
 * The top bar: the brand, and for a signed-in owner the navigation, their email and Sign out. The
 * Users, Settings and Jobs links exist only for Global-ReadWrite (the server refuses everyone else).
 */
export function AppHeader({ account, onSignOut }: AppHeaderProps) {
  const path = usePath();
  const admin =
    !!account && !account.mustChangePassword && hasPermission(account, Permissions.globalReadWrite);
  const pending = usePendingCount(admin, path);
  const current = (to: string) => (to === "/" ? path === "/" : path.startsWith(to));

  return (
    <header className="flex flex-wrap items-center gap-5 border-b border-stone-200 bg-white px-5 py-2.5 dark:border-stone-800 dark:bg-stone-900">
      <Link to="/" className="text-[17px] font-bold tracking-tight">
        {strings.appName}
      </Link>
      {account && (
        <>
          <nav aria-label={strings.header.nav} className="flex flex-1 flex-wrap gap-0.5">
            <Link
              to="/"
              aria-current={current("/") ? "page" : undefined}
              className={tabClass(current("/"))}
            >
              {strings.header.vaults}
            </Link>
            {admin && (
              <>
                <Link
                  to="/users"
                  aria-current={current("/users") ? "page" : undefined}
                  className={tabClass(current("/users"))}
                >
                  {strings.header.users}
                  {pending > 0 && (
                    <span
                      data-testid="pending-count"
                      className="ml-1.5 rounded-full bg-amber-200 px-1.5 text-xs font-semibold text-amber-950 dark:bg-amber-300"
                    >
                      <span aria-hidden="true">{pending}</span>
                      <span className="sr-only">, {strings.header.pending(pending)}</span>
                    </span>
                  )}
                </Link>
                <Link
                  to="/settings"
                  aria-current={current("/settings") ? "page" : undefined}
                  className={tabClass(current("/settings"))}
                >
                  {strings.header.settings}
                </Link>
                <Link
                  to="/jobs"
                  aria-current={current("/jobs") ? "page" : undefined}
                  className={tabClass(current("/jobs"))}
                >
                  {strings.header.jobs}
                </Link>
              </>
            )}
          </nav>
          <div className="ml-auto flex items-center gap-3 text-sm text-stone-600 dark:text-stone-300">
            <span data-testid="account-email">{account.email}</span>
            <Button variant="ghost" className="text-sm" onClick={onSignOut}>
              {strings.header.signOut}
            </Button>
          </div>
        </>
      )}
    </header>
  );
}
