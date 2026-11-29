import { AppHeader } from "../components/AppHeader";
import type { Account } from "../services/api/auth";
import { strings } from "../strings";

/** The vault list (mockup tab "Vaults"). Creating and listing vaults arrive with the vault work. */
export default function VaultsPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <h1 className="text-xl font-semibold tracking-tight">{strings.vaults.title}</h1>
        <div className="mt-4 rounded-xl border border-dashed border-stone-300 px-4 py-12 text-center text-stone-600 dark:border-stone-700 dark:text-stone-300">
          <p>{strings.vaults.empty}</p>
        </div>
      </main>
    </>
  );
}
