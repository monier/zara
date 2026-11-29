import { useCallback, useEffect, useState, type FormEvent } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { FormError } from "../components/FormError";
import {
  announceUsersChanged,
  createUserWithTemporaryPassword,
  resetUserPassword,
} from "../services/admin";
import * as api from "../services/api/admin";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";

const PAGE_SIZE = 200;
const ROLES: api.Role[] = ["Standard", "SuperAdmin"];

type Confirmation = { kind: "reject" | "delete" | "reset"; user: api.AdminUser };

const statusClass: Record<string, string> = {
  active: "bg-emerald-100 text-emerald-900 dark:bg-emerald-900/50 dark:text-emerald-100",
  pending: "bg-amber-100 text-amber-950 dark:bg-amber-900/50 dark:text-amber-100",
  disabled: "bg-red-100 text-red-900 dark:bg-red-900/50 dark:text-red-100",
};

const selectClass =
  "min-h-8 rounded-lg border border-stone-300 bg-white px-2 py-1 text-sm text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 disabled:cursor-not-allowed disabled:opacity-60 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:focus-visible:outline-teal-400";

function failure(caught: unknown): string {
  return errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR");
}

/**
 * User administration (mockup tab "Users", Global-ReadWrite only): pending registrations first
 * with Approve / Reject; role, disable, reset password and delete for the others; add a user and
 * see the temporary password once. The server enforces every rule; the page mirrors them.
 */
export default function UsersPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const [users, setUsers] = useState<api.AdminUser[]>([]);
  const [total, setTotal] = useState(0);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<api.Role>("Standard");
  const [temporary, setTemporary] = useState<{
    email: string;
    password: string;
    reset: boolean;
  } | null>(null);
  const [copied, setCopied] = useState(false);
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);

  const show = useCallback((page: api.Page<api.AdminUser>, append: boolean) => {
    setUsers((previous) => (append ? [...previous, ...page.items] : page.items));
    setTotal(page.page.total);
    setLoaded(true);
  }, []);

  const load = useCallback(
    async (skip = 0) => show(await api.listUsers({ skip, take: PAGE_SIZE }), skip > 0),
    [show],
  );

  useEffect(() => {
    api
      .listUsers({ take: PAGE_SIZE })
      .then((page) => show(page, false))
      .catch((caught: unknown) => setError(failure(caught)));
  }, [show]);

  /** Runs one administration action, then reloads the list and the header's pending count. */
  const run = async (action: () => Promise<string | undefined>) => {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const message = await action();
      if (message) setNotice(message);
    } catch (caught) {
      setError(failure(caught));
    } finally {
      await load().catch(() => undefined);
      announceUsersChanged();
      setBusy(false);
    }
  };

  const add = (event: FormEvent) => {
    event.preventDefault();
    void run(async () => {
      const created = await createUserWithTemporaryPassword(email.trim(), role);
      setTemporary({
        email: created.user.email,
        password: created.temporaryPassword,
        reset: false,
      });
      setCopied(false);
      setEmail("");
      setRole("Standard");
    });
  };

  const update = (
    user: api.AdminUser,
    fields: { role?: api.Role; status?: "active" | "disabled" },
  ) =>
    run(async () => {
      await api.updateUser(user.id, {
        email: user.email,
        role: fields.role ?? user.role,
        status: fields.status ?? (user.status === "disabled" ? "disabled" : "active"),
      });
      return strings.users.updated(user.email);
    });

  const approve = (user: api.AdminUser) =>
    run(async () => {
      await api.approveUser(user.id);
      return strings.users.approved(user.email);
    });

  const confirm = () => {
    if (!confirmation) return;
    const { kind, user } = confirmation;
    void run(async () => {
      try {
        if (kind === "reset") {
          const reset = await resetUserPassword(user.id);
          setTemporary({ email: user.email, password: reset.temporaryPassword, reset: true });
          setCopied(false);
          return;
        }
        await api.deleteUser(user.id);
        return kind === "reject"
          ? strings.users.rejected(user.email)
          : strings.users.deleted(user.email);
      } finally {
        setConfirmation(null);
      }
    });
  };

  const copyTemporary = async () => {
    if (!temporary) return;
    try {
      await navigator.clipboard.writeText(temporary.password);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };

  const dialog = confirmation
    ? {
        reject: strings.users.confirmReject,
        delete: strings.users.confirmDelete,
        reset: strings.users.confirmReset,
      }[confirmation.kind]
    : null;

  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <h1 className="text-xl font-semibold tracking-tight">{strings.users.title}</h1>

        {temporary && (
          <div
            role="status"
            className="mt-4 flex flex-wrap items-center gap-3 rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-950 dark:border-amber-700 dark:bg-amber-950 dark:text-amber-50"
          >
            <span className="grow">
              {strings.users.temporaryPassword} <strong>{temporary.email}</strong>:{" "}
              <strong data-testid="temporary-password" className="font-mono text-base">
                {temporary.password}
              </strong>{" "}
              — {strings.users.temporaryNotice}
              {temporary.reset && <> {strings.users.temporaryReset}</>}
            </span>
            <Button className="text-sm" onClick={() => void copyTemporary()}>
              {copied ? strings.users.copied : strings.users.copy}
            </Button>
            <Button variant="ghost" className="text-sm" onClick={() => setTemporary(null)}>
              {strings.users.done}
            </Button>
          </div>
        )}

        <form
          onSubmit={add}
          className="mt-4 flex flex-wrap items-center gap-2 rounded-xl border border-stone-200 bg-white p-3 dark:border-stone-800 dark:bg-stone-900"
        >
          <input
            type="email"
            required
            aria-label={strings.users.newEmail}
            placeholder={strings.users.newEmailPlaceholder}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="min-h-9 min-w-52 grow rounded-lg border border-stone-300 bg-white px-3 py-1.5 text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:focus-visible:outline-teal-400"
          />
          <select
            aria-label={strings.users.newRole}
            value={role}
            onChange={(e) => setRole(e.target.value as api.Role)}
            className={selectClass}
          >
            {ROLES.map((r) => (
              <option key={r}>{r}</option>
            ))}
          </select>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? strings.users.adding : strings.users.add}
          </Button>
        </form>

        <div className="mt-3">
          <FormError message={error} />
          <p role="status" className="min-h-5 text-sm text-stone-600 dark:text-stone-300">
            {notice}
          </p>
        </div>

        <div className="mt-2 overflow-x-auto rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900">
          <table className="w-full border-collapse text-left text-sm" aria-busy={!loaded}>
            <caption className="sr-only">{strings.users.tableLabel}</caption>
            <thead className="border-b border-stone-200 text-xs tracking-wide text-stone-600 uppercase dark:border-stone-800 dark:text-stone-300">
              <tr>
                <th scope="col" className="px-3 py-2 font-semibold">
                  {strings.users.columns.email}
                </th>
                <th scope="col" className="px-3 py-2 font-semibold">
                  {strings.users.columns.role}
                </th>
                <th scope="col" className="px-3 py-2 font-semibold">
                  {strings.users.columns.status}
                </th>
                <th scope="col" className="px-3 py-2 font-semibold">
                  {strings.users.columns.method}
                </th>
                <th scope="col" className="px-3 py-2 font-semibold">
                  {strings.users.columns.lastSignIn}
                </th>
                <th scope="col" className="px-3 py-2 font-semibold">
                  <span className="sr-only">{strings.users.columns.actions}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {users.map((user) => {
                const self = user.id === account.id;
                const pending = user.status === "pending";
                return (
                  <tr
                    key={user.id}
                    data-testid="user-row"
                    data-email={user.email}
                    className="border-b border-stone-100 last:border-0 dark:border-stone-800"
                  >
                    <td className="px-3 py-2">
                      {user.email}
                      {self && (
                        <span className="ml-1 text-stone-600 dark:text-stone-300">
                          {strings.users.you}
                        </span>
                      )}
                    </td>
                    <td className="px-3 py-2">
                      <select
                        aria-label={strings.users.roleOf(user.email)}
                        value={user.role}
                        disabled={busy || pending || user.lastAdministrator}
                        onChange={(e) => void update(user, { role: e.target.value as api.Role })}
                        className={selectClass}
                      >
                        {ROLES.map((r) => (
                          <option key={r}>{r}</option>
                        ))}
                      </select>
                    </td>
                    <td className="px-3 py-2">
                      <span
                        className={`rounded-full px-2 py-0.5 text-xs font-semibold ${statusClass[user.status] ?? ""}`}
                      >
                        {strings.users.statuses[user.status] ?? user.status}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-stone-600 dark:text-stone-300">
                      {strings.users.methods[user.authMethod] ?? user.authMethod}
                    </td>
                    <td className="px-3 py-2 text-stone-600 dark:text-stone-300">
                      {user.lastSignInAt
                        ? new Date(user.lastSignInAt).toLocaleString()
                        : strings.users.never}
                    </td>
                    <td className="px-3 py-2">
                      <div className="flex flex-wrap justify-end gap-1">
                        {pending ? (
                          <>
                            <Button
                              variant="primary"
                              className="text-sm"
                              disabled={busy}
                              aria-label={`${strings.users.approve} ${user.email}`}
                              onClick={() => void approve(user)}
                            >
                              {strings.users.approve}
                            </Button>
                            <Button
                              className="text-sm"
                              disabled={busy}
                              aria-label={`${strings.users.reject} ${user.email}`}
                              onClick={() => setConfirmation({ kind: "reject", user })}
                            >
                              {strings.users.reject}
                            </Button>
                          </>
                        ) : (
                          <>
                            {user.authMethod === "password" && (
                              <Button
                                variant="ghost"
                                className="text-sm"
                                disabled={busy || self}
                                aria-label={`${strings.users.resetPassword} ${user.email}`}
                                onClick={() => setConfirmation({ kind: "reset", user })}
                              >
                                {strings.users.resetPassword}
                              </Button>
                            )}
                            <Button
                              variant="ghost"
                              className="text-sm"
                              disabled={busy || self || user.lastAdministrator}
                              aria-label={`${user.status === "active" ? strings.users.disable : strings.users.enable} ${user.email}`}
                              onClick={() =>
                                void update(user, {
                                  status: user.status === "active" ? "disabled" : "active",
                                })
                              }
                            >
                              {user.status === "active"
                                ? strings.users.disable
                                : strings.users.enable}
                            </Button>
                            <Button
                              variant="ghost"
                              className="text-sm text-red-700 dark:text-red-400"
                              disabled={busy || self || user.lastAdministrator}
                              aria-label={`${strings.users.delete} ${user.email}`}
                              onClick={() => setConfirmation({ kind: "delete", user })}
                            >
                              {strings.users.delete}
                            </Button>
                          </>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
        {users.length < total && (
          <div className="mt-3">
            <Button onClick={() => void load(users.length)} disabled={busy}>
              {strings.users.loadMore}
            </Button>
          </div>
        )}
        <p className="mt-4 text-sm text-stone-600 dark:text-stone-300">{strings.users.hint}</p>
      </main>

      <ConfirmDialog
        open={!!confirmation}
        title={dialog?.title ?? ""}
        body={confirmation && dialog ? dialog.body(confirmation.user.email) : ""}
        action={dialog?.action ?? ""}
        busy={busy}
        onConfirm={confirm}
        onCancel={() => setConfirmation(null)}
      />
    </>
  );
}
