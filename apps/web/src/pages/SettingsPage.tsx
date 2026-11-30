import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { SsoProvidersCard } from "../components/SsoProvidersCard";
import * as api from "../services/api/admin";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";

const MIB = 1024 * 1024;
const GIB = 1024 * MIB;

/**
 * The limits as the page edits them, in display units. Bounds mirror the server's
 * services.SettingBounds (plan section 9.1); the server enforces them whatever the page sends.
 */
const LIMITS = [
  {
    key: "textItemBytes",
    label: strings.settings.textItem,
    unit: MIB,
    unitLabel: strings.settings.units.mib,
    min: 1,
    max: 16,
  },
  {
    key: "fileBytes",
    label: strings.settings.file,
    unit: MIB,
    unitLabel: strings.settings.units.mib,
    min: 1,
    max: 2048,
  },
  {
    key: "vaultBytes",
    label: strings.settings.vault,
    unit: GIB,
    unitLabel: strings.settings.units.gib,
    min: 1,
    max: 100,
  },
  {
    key: "itemsPerVault",
    label: strings.settings.items,
    unit: 1,
    unitLabel: strings.settings.units.items,
    min: 1,
    max: 1000,
  },
] as const;

type LimitKey = (typeof LIMITS)[number]["key"];

/** The Retention card's values (plan section 9.1): whole hours and days. */
const RETENTION = [
  {
    key: "defaultLifetimeHours",
    label: strings.settings.defaultLifetime,
    hint: "",
    unitLabel: strings.settings.units.hours,
    min: 1,
    max: 168,
  },
  {
    key: "maxLifetimeHours",
    label: strings.settings.maxLifetime,
    hint: strings.settings.maxLifetimeHint,
    unitLabel: strings.settings.units.hours,
    min: 1,
    max: 168,
  },
  {
    key: "retentionDays",
    label: strings.settings.accountRetention,
    hint: strings.settings.accountRetentionHint,
    unitLabel: strings.settings.units.days,
    min: 30,
    max: 365,
  },
] as const;

type RetentionKey = (typeof RETENTION)[number]["key"];

const numberClass =
  "min-h-8 w-24 rounded-lg border border-stone-300 bg-white px-2 py-1 text-right text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:focus-visible:outline-teal-400";

function Card({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section
      aria-labelledby={id}
      className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900"
    >
      <h2 id={id} className="mb-2 text-base font-semibold">
        {title}
      </h2>
      {children}
    </section>
  );
}

const rowClass =
  "flex items-center justify-between gap-4 border-t border-stone-100 py-2.5 first-of-type:border-0 dark:border-stone-800";

/**
 * Instance settings (mockup tab "Settings", Global-ReadWrite only): the Registration, Limits and
 * Retention cards, then the Single sign-on card (its own form and routes). The settings form always
 * sends every setting back, so values it does not show are kept.
 */
export default function SettingsPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const [settings, setSettings] = useState<api.InstanceSettings | null>(null);
  const [limits, setLimits] = useState<Record<LimitKey, string>>({
    textItemBytes: "",
    fileBytes: "",
    vaultBytes: "",
    itemsPerVault: "",
  });
  const [retention, setRetention] = useState<Record<RetentionKey, string>>({
    defaultLifetimeHours: "",
    maxLifetimeHours: "",
    retentionDays: "",
  });
  const [autoApprove, setAutoApprove] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);

  const show = (value: api.InstanceSettings) => {
    setSettings(value);
    setAutoApprove(value.registration.autoApprove);
    setRetention({
      defaultLifetimeHours: String(value.vault.defaultLifetimeHours),
      maxLifetimeHours: String(value.vault.maxLifetimeHours),
      retentionDays: String(value.accounts.retentionDays),
    });
    setLimits(
      Object.fromEntries(
        LIMITS.map(({ key, unit }) => [
          key,
          String(Math.round((value.limits[key] / unit) * 100) / 100),
        ]),
      ) as Record<LimitKey, string>,
    );
  };

  useEffect(() => {
    api
      .getSettings()
      .then(show)
      .catch((caught: unknown) =>
        setError(errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR")),
      );
  }, []);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!settings) return;
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const next: api.InstanceSettings = {
        ...settings,
        registration: { autoApprove },
        limits: Object.fromEntries(
          LIMITS.map(({ key, unit }) => [key, Math.round(Number(limits[key]) * unit)]),
        ) as api.InstanceSettings["limits"],
        vault: {
          defaultLifetimeHours: Math.round(Number(retention.defaultLifetimeHours)),
          maxLifetimeHours: Math.round(Number(retention.maxLifetimeHours)),
        },
        accounts: { retentionDays: Math.round(Number(retention.retentionDays)) },
      };
      show(await api.putSettings(next));
      setSaved(true);
    } catch (caught) {
      setError(
        caught instanceof ApiError && caught.code === "VALIDATION_ERROR"
          ? caught.message
          : errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR"),
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <h1 className="text-xl font-semibold tracking-tight">{strings.settings.title}</h1>
        <form onSubmit={save} aria-busy={!settings}>
          <div className="mt-4 grid gap-4 md:grid-cols-2">
            <Card id="settings-registration" title={strings.settings.registration}>
              <div className={rowClass}>
                <label htmlFor="settings-auto-approve" className="grow">
                  {strings.settings.autoApprove}
                  <span className="block text-sm text-stone-600 dark:text-stone-300">
                    {strings.settings.autoApproveHint}
                  </span>
                </label>
                <input
                  id="settings-auto-approve"
                  type="checkbox"
                  role="switch"
                  checked={autoApprove}
                  disabled={!settings}
                  onChange={(e) => setAutoApprove(e.target.checked)}
                  className="size-5 accent-teal-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:accent-teal-400"
                />
              </div>
              <div className={rowClass}>
                <span>{strings.settings.registrationRate}</span>
                <span className="text-sm text-stone-600 dark:text-stone-300">
                  {strings.settings.registrationRateValue}
                </span>
              </div>
            </Card>
            <Card id="settings-limits" title={strings.settings.limits}>
              {LIMITS.map(({ key, label, unitLabel, min, max }) => (
                <div key={key} className={rowClass}>
                  <label htmlFor={`settings-${key}`}>{label}</label>
                  <span className="flex items-center gap-2">
                    <input
                      id={`settings-${key}`}
                      type="number"
                      inputMode="decimal"
                      required
                      min={min}
                      max={max}
                      step="any"
                      disabled={!settings}
                      aria-describedby={`settings-${key}-unit`}
                      value={limits[key]}
                      onChange={(e) =>
                        setLimits((current) => ({ ...current, [key]: e.target.value }))
                      }
                      className="min-h-8 w-24 rounded-lg border border-stone-300 bg-white px-2 py-1 text-right text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:border-stone-600 dark:bg-stone-900 dark:text-stone-100 dark:focus-visible:outline-teal-400"
                    />
                    <span
                      id={`settings-${key}-unit`}
                      className="min-w-11 text-sm text-stone-600 dark:text-stone-300"
                    >
                      {unitLabel}
                    </span>
                  </span>
                </div>
              ))}
            </Card>
            <Card id="settings-retention" title={strings.settings.retention}>
              {RETENTION.map(({ key, label, hint, unitLabel, min, max }) => (
                <div key={key} className={rowClass}>
                  <label htmlFor={`settings-${key}`}>
                    {label}
                    {hint && (
                      <span className="block text-sm text-stone-600 dark:text-stone-300">
                        {hint}
                      </span>
                    )}
                  </label>
                  <span className="flex items-center gap-2">
                    <input
                      id={`settings-${key}`}
                      type="number"
                      inputMode="numeric"
                      required
                      min={min}
                      max={max}
                      step={1}
                      disabled={!settings}
                      aria-describedby={`settings-${key}-unit`}
                      value={retention[key]}
                      onChange={(e) =>
                        setRetention((current) => ({ ...current, [key]: e.target.value }))
                      }
                      className={numberClass}
                    />
                    <span
                      id={`settings-${key}-unit`}
                      className="min-w-11 text-sm text-stone-600 dark:text-stone-300"
                    >
                      {unitLabel}
                    </span>
                  </span>
                </div>
              ))}
            </Card>
          </div>
          <div className="mt-4 flex flex-wrap items-center gap-3">
            <Button type="submit" variant="primary" disabled={busy || !settings}>
              {busy ? strings.settings.saving : strings.settings.save}
            </Button>
            <p role="status" className="text-sm text-stone-600 dark:text-stone-300">
              {saved ? strings.settings.saved : ""}
            </p>
          </div>
          <div className="mt-2">
            <FormError message={error} />
          </div>
        </form>
        <SsoProvidersCard />
      </main>
    </>
  );
}
