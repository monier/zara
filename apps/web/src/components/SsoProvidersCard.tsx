import { useEffect, useState, type FormEvent } from "react";
import * as api from "../services/api/admin";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";
import { Button } from "./Button";
import { ConfirmDialog } from "./ConfirmDialog";
import { FormError } from "./FormError";
import { TextField } from "./TextField";

const text = strings.settings.sso;

const EMPTY = { name: "", issuer: "", clientId: "", clientSecret: "" };

const rowClass =
  "flex flex-wrap items-center justify-between gap-3 border-t border-stone-100 py-2.5 first-of-type:border-0 dark:border-stone-800";

function failure(caught: unknown): string {
  if (caught instanceof ApiError && caught.code === "VALIDATION_ERROR") return caught.message;
  return errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR");
}

/**
 * The "Single sign-on (OIDC)" card of Settings (Global-ReadWrite): one row per provider with its
 * enable switch, Edit and Remove; a form to add or edit one; the redirect URI to copy into the
 * provider. The client secret is write-only: it is sent, never shown again.
 */
export function SsoProvidersCard() {
  const [providers, setProviders] = useState<api.OidcProvider[] | null>(null);
  const [redirectUri, setRedirectUri] = useState<string | null>(null);
  const [fields, setFields] = useState(EMPTY);
  const [editing, setEditing] = useState<api.OidcProvider | null>(null);
  const [removing, setRemoving] = useState<api.OidcProvider | null>(null);
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [toggling, setToggling] = useState<string | null>(null);

  const load = async () => {
    const out = await api.listOidcProviders();
    setProviders(out.providers);
    setRedirectUri(out.redirectUri);
  };

  useEffect(() => {
    api
      .listOidcProviders()
      .then((out) => {
        setProviders(out.providers);
        setRedirectUri(out.redirectUri);
      })
      .catch((caught: unknown) => setError(failure(caught)));
  }, []);

  const toggle = async (provider: api.OidcProvider, enabled: boolean) => {
    if (toggling) return;
    setToggling(provider.id);
    setError("");
    setStatus("");
    try {
      await api.updateOidcProvider(provider.id, {
        name: provider.name,
        issuer: provider.issuer,
        clientId: provider.clientId,
        enabled,
      });
      await load();
      setStatus(text.saved(provider.name));
    } catch (caught) {
      setError(failure(caught));
    } finally {
      setToggling(null);
    }
  };

  const startEdit = (provider: api.OidcProvider) => {
    setEditing(provider);
    setFields({
      name: provider.name,
      issuer: provider.issuer,
      clientId: provider.clientId,
      clientSecret: "",
    });
    setError("");
    setStatus("");
    document.getElementById("sso-name")?.focus();
  };

  const cancelEdit = () => {
    setEditing(null);
    setFields(EMPTY);
    setError("");
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    setStatus("");
    try {
      const base = { name: fields.name, issuer: fields.issuer, clientId: fields.clientId };
      if (editing) {
        await api.updateOidcProvider(editing.id, {
          ...base,
          enabled: editing.enabled,
          ...(fields.clientSecret ? { clientSecret: fields.clientSecret } : {}),
        });
        setStatus(text.saved(fields.name.trim()));
      } else {
        await api.createOidcProvider({ ...base, clientSecret: fields.clientSecret, enabled: true });
        setStatus(text.added(fields.name.trim()));
      }
      setEditing(null);
      setFields(EMPTY);
      await load();
    } catch (caught) {
      setError(failure(caught));
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!removing) return;
    setBusy(true);
    setError("");
    try {
      await api.deleteOidcProvider(removing.id);
      setStatus(text.removed(removing.name));
      if (editing?.id === removing.id) cancelEdit();
      await load();
    } catch (caught) {
      setError(failure(caught));
    } finally {
      setRemoving(null);
      setBusy(false);
    }
  };

  const copy = async () => {
    if (!redirectUri) return;
    try {
      await navigator.clipboard.writeText(redirectUri);
      setStatus(text.copied);
    } catch {
      setStatus("");
    }
  };

  const set = (key: keyof typeof EMPTY) => (event: { target: { value: string } }) =>
    setFields((current) => ({ ...current, [key]: event.target.value }));

  return (
    <section
      aria-labelledby="settings-sso"
      aria-busy={providers === null}
      className="mt-4 rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900"
    >
      <h2 id="settings-sso" className="mb-2 text-base font-semibold">
        {text.title}
      </h2>
      {providers && providers.length === 0 && (
        <p className="text-sm text-stone-600 dark:text-stone-300">{text.none}</p>
      )}
      {providers && providers.length > 0 && (
        <ul aria-label={text.title}>
          {providers.map((provider) => (
            <li key={provider.id} className={rowClass}>
              <span className="min-w-0">
                <span className="font-medium">{provider.name}</span>
                <span className="block font-mono text-sm break-all text-stone-600 dark:text-stone-300">
                  {provider.issuer}
                </span>
                {provider.accounts > 0 && (
                  <span className="block text-sm text-stone-600 dark:text-stone-300">
                    {text.accounts(provider.accounts)}
                  </span>
                )}
              </span>
              <span className="flex items-center gap-2">
                <input
                  type="checkbox"
                  role="switch"
                  aria-label={text.enable(provider.name)}
                  aria-busy={toggling === provider.id}
                  checked={provider.enabled}
                  onChange={(e) => void toggle(provider, e.target.checked)}
                  className="size-5 accent-teal-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:accent-teal-400"
                />
                <Button
                  type="button"
                  variant="ghost"
                  aria-label={text.editLabel(provider.name)}
                  onClick={() => startEdit(provider)}
                >
                  {text.edit}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  aria-label={text.removeLabel(provider.name)}
                  className="text-red-700 dark:text-red-400"
                  onClick={() => setRemoving(provider)}
                >
                  {text.remove}
                </Button>
              </span>
            </li>
          ))}
        </ul>
      )}
      <form
        onSubmit={submit}
        className="mt-3 border-t border-stone-200 pt-3 dark:border-stone-800"
        aria-label={editing ? text.editLabel(editing.name) : text.add}
      >
        <TextField
          id="sso-name"
          label={text.name}
          required
          maxLength={60}
          placeholder={text.namePlaceholder}
          value={fields.name}
          onChange={set("name")}
        />
        <TextField
          id="sso-issuer"
          label={text.issuer}
          type="url"
          required
          maxLength={300}
          placeholder={text.issuerPlaceholder}
          value={fields.issuer}
          onChange={set("issuer")}
        />
        <TextField
          id="sso-client-id"
          label={text.clientId}
          required
          maxLength={255}
          autoComplete="off"
          value={fields.clientId}
          onChange={set("clientId")}
        />
        <TextField
          id="sso-client-secret"
          label={text.clientSecret}
          type="password"
          required={!editing}
          maxLength={1024}
          autoComplete="new-password"
          aria-describedby="sso-secret-hint"
          value={fields.clientSecret}
          onChange={set("clientSecret")}
        />
        <p id="sso-secret-hint" className="-mt-2 mb-3 text-sm text-stone-600 dark:text-stone-300">
          {editing ? text.secretKeepHint : text.secretHint}
        </p>
        {redirectUri ? (
          <div className="mb-3 flex flex-wrap items-center gap-2 text-sm text-stone-600 dark:text-stone-300">
            <span id="sso-redirect-label">{text.redirectUri}:</span>
            <code
              aria-labelledby="sso-redirect-label"
              data-testid="sso-redirect-uri"
              className="font-mono break-all text-stone-900 dark:text-stone-100"
            >
              {redirectUri}
            </code>
            <Button type="button" variant="ghost" onClick={() => void copy()}>
              {text.copy}
            </Button>
          </div>
        ) : (
          <p className="mb-3 text-sm text-stone-600 dark:text-stone-300">{text.unavailable}</p>
        )}
        <FormError message={error} />
        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" disabled={busy || providers === null}>
            {busy ? text.adding : editing ? text.saveEdit : text.add}
          </Button>
          {editing && (
            <Button type="button" variant="ghost" onClick={cancelEdit}>
              {text.cancelEdit}
            </Button>
          )}
          <p role="status" className="text-sm text-stone-600 dark:text-stone-300">
            {status}
          </p>
        </div>
      </form>
      <ConfirmDialog
        open={!!removing}
        title={text.confirmRemove.title}
        body={removing ? text.confirmRemove.body(removing.name) : ""}
        action={text.confirmRemove.action}
        busy={busy}
        onConfirm={() => void remove()}
        onCancel={() => setRemoving(null)}
      />
    </section>
  );
}
