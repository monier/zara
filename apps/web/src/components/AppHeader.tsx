import { strings } from "../strings";
import { Button } from "./Button";
import { Link } from "./Link";

interface AppHeaderProps {
  /** The signed-in account's email; without it only the brand shows. */
  email?: string;
  onSignOut?: () => void;
}

/** The top bar: the brand, and for a signed-in owner the navigation, their email and Sign out. */
export function AppHeader({ email, onSignOut }: AppHeaderProps) {
  return (
    <header className="flex flex-wrap items-center gap-5 border-b border-stone-200 bg-white px-5 py-2.5 dark:border-stone-800 dark:bg-stone-900">
      <Link to="/" className="text-[17px] font-bold tracking-tight">
        {strings.appName}
      </Link>
      {email && (
        <>
          <nav aria-label={strings.header.nav} className="flex flex-1 gap-0.5">
            <Link
              to="/"
              aria-current="page"
              className="rounded-md bg-stone-100 px-2.5 py-1 font-semibold dark:bg-stone-800"
            >
              {strings.header.vaults}
            </Link>
          </nav>
          <div className="ml-auto flex items-center gap-3 text-sm text-stone-600 dark:text-stone-300">
            <span data-testid="account-email">{email}</span>
            <Button variant="ghost" className="text-sm" onClick={onSignOut}>
              {strings.header.signOut}
            </Button>
          </div>
        </>
      )}
    </header>
  );
}
