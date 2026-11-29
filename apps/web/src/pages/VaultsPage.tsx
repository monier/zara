import { useEffect, useState } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { Link } from "../components/Link";
import { useNow } from "../hooks/useNow";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { listVaults, type VaultSummary } from "../services/api/vaults";
import { formatVaultId } from "../services/crypto";
import { navigate } from "../services/navigation";
import {
  MissingAccountKeyError,
  accountKey,
  createVault,
  openVault,
  rotatePendingVaults,
} from "../services/vaults";
import { errorMessage, strings } from "../strings";
import { formatTimeLeft } from "../utils/time";

/** The owner is warned when failed_total − failed_ack exceeds this (plan section 6.2). */
const WARNING_THRESHOLD = 10;

interface Row {
  vault: VaultSummary;
  name: string | null;
  vaultId: string | null;
}

/** The message for anything a vault call can throw. */
export function failureMessage(error: unknown): string {
  if (error instanceof ApiError) return errorMessage(error.code, error.data);
  if (error instanceof MissingAccountKeyError) return errorMessage("MISSING_ACCOUNT_KEY");
  return errorMessage("INTERNAL_SERVER_ERROR");
}

/** Decrypts the names and IDs of the listed vaults in this browser. */
async function decryptRows(vaults: VaultSummary[]): Promise<Row[]> {
  const uk = await accountKey();
  return Promise.all(
    vaults.map(async (vault) => {
      try {
        const opened = await openVault(vault, uk);
        return { vault, name: opened.name, vaultId: opened.vaultId };
      } catch {
        return { vault, name: null, vaultId: null };
      }
    }),
  );
}

/** The vault list (mockup tab "Vaults"): names decrypted here, ID, item count, time left. */
export default function VaultsPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const [rows, setRows] = useState<Row[] | null>(null);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const now = useNow(15_000);

  useEffect(() => {
    let active = true;
    listVaults()
      // Automatic rotations the server asked for while the owner was away happen now
      // (plan section 6.2): the server cannot change a password it never knows.
      .then(async ({ vaults }) =>
        (await rotatePendingVaults(vaults)) > 0 ? (await listVaults()).vaults : vaults,
      )
      .then((vaults) => decryptRows(vaults))
      .then((decrypted) => {
        if (active) setRows(decrypted);
      })
      .catch((e: unknown) => {
        if (active) {
          setRows([]);
          setError(failureMessage(e));
        }
      });
    return () => {
      active = false;
    };
  }, []);

  const onNew = async () => {
    setCreating(true);
    setError("");
    try {
      const vault = await createVault();
      navigate(`/vaults/${vault.id}`);
    } catch (e) {
      setError(failureMessage(e));
      setCreating(false);
    }
  };

  const newButton = (
    <Button variant="primary" onClick={() => void onNew()} disabled={creating}>
      {creating ? strings.vaults.creating : strings.vaults.newVault}
    </Button>
  );

  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <div className="flex items-center justify-between gap-2">
          <h1 className="text-xl font-semibold tracking-tight">{strings.vaults.title}</h1>
          {rows && rows.length > 0 && newButton}
        </div>
        {error && (
          <div className="mt-3">
            <FormError message={error} />
          </div>
        )}
        {rows === null ? (
          <p className="mt-4 text-sm text-stone-600 dark:text-stone-300" role="status">
            {strings.loading}
          </p>
        ) : rows.length === 0 ? (
          <div className="mt-4 rounded-xl border border-dashed border-stone-300 px-4 py-12 text-center text-stone-600 dark:border-stone-700 dark:text-stone-300">
            <p className="mb-3">{strings.vaults.empty}</p>
            {newButton}
            <p className="mt-3 text-sm">{strings.vaults.emptyHint}</p>
          </div>
        ) : (
          <ul className="mt-4 grid gap-2" aria-label={strings.vaults.listLabel}>
            {rows.map(({ vault, name, vaultId }) => {
              const label = name ?? strings.vaults.unreadable;
              return (
                <li key={vault.id}>
                  <Link
                    to={`/vaults/${vault.id}`}
                    data-testid="vault-row"
                    aria-label={strings.vaults.open(label)}
                    className="flex w-full items-center gap-3 rounded-[10px] border border-stone-200 bg-white px-3.5 py-3 hover:border-teal-700 dark:border-stone-800 dark:bg-stone-900 dark:hover:border-teal-400"
                  >
                    <span
                      aria-hidden="true"
                      className="inline-block size-2 flex-none rounded-full bg-green-700 dark:bg-green-400"
                    />
                    <span
                      className="min-w-0 flex-1 truncate font-semibold"
                      data-testid="vault-name"
                    >
                      {label}
                    </span>
                    {vault.failedTotal - vault.failedAck > WARNING_THRESHOLD && (
                      <span
                        data-testid="vault-warning"
                        className="text-sm whitespace-nowrap text-amber-800 dark:text-amber-300"
                      >
                        {strings.vaults.failed(vault.failedTotal)}
                      </span>
                    )}
                    <span
                      className="font-mono text-sm whitespace-nowrap text-stone-600 dark:text-stone-300"
                      data-testid="vault-id"
                    >
                      {vaultId ? formatVaultId(vaultId) : ""}
                    </span>
                    <span className="text-sm whitespace-nowrap text-stone-600 dark:text-stone-300">
                      {strings.vaults.items(vault.itemCount)}
                    </span>
                    <span className="text-sm whitespace-nowrap text-stone-600 dark:text-stone-300">
                      {formatTimeLeft(Date.parse(vault.expiresAt) - now)}
                    </span>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}
      </main>
    </>
  );
}
