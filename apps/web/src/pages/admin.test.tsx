import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  AdminUser,
  InstanceSettings,
  JobDefinition,
  JobRun,
  OidcProvider,
} from "../services/api/admin";
import JobsPage from "./JobsPage";
import type { Account } from "../services/api/auth";
import SettingsPage from "./SettingsPage";
import UsersPage from "./UsersPage";

const admin = vi.hoisted(() => ({
  createUserWithTemporaryPassword: vi.fn(),
  resetUserPassword: vi.fn(),
  announceUsersChanged: vi.fn(),
  USERS_CHANGED_EVENT: "zara:users-changed",
}));
vi.mock("../services/admin", () => admin);

const me: Account = {
  id: "u1",
  email: "admin@example.test",
  role: "SuperAdmin",
  status: "active",
  authMethod: "password",
  mustChangePassword: false,
  permissions: ["Global-ReadWrite"],
  kdfSalt: "",
  kdfParams: { algorithm: "argon2id", memoryKiB: 65536, iterations: 3, parallelism: 1 },
  wrappedAccountKey: "",
};

function row(overrides: Partial<AdminUser>): AdminUser {
  return {
    id: "u1",
    email: "admin@example.test",
    role: "SuperAdmin",
    status: "active",
    authMethod: "password",
    mustChangePassword: false,
    lastAdministrator: true,
    createdAt: "2026-11-29T10:00:00Z",
    lastSignInAt: null,
    ...overrides,
  };
}

const users = [
  row({
    id: "u2",
    email: "user@example.test",
    role: "Standard",
    status: "pending",
    lastAdministrator: false,
  }),
  row({}),
];

const settings: InstanceSettings = {
  registration: { autoApprove: false },
  limits: {
    textItemBytes: 4194304,
    fileBytes: 2147483648,
    vaultBytes: 10737418240,
    itemsPerVault: 100,
  },
  vault: { defaultLifetimeHours: 5, maxLifetimeHours: 168 },
  accounts: { retentionDays: 90 },
};

const finished: JobRun = {
  id: 41,
  job: "vault-retention",
  name: "Vault retention — delete expired vaults",
  trigger: "schedule",
  requestedBy: null,
  status: "succeeded",
  attempt: 1,
  createdAt: "2026-11-29T10:00:00Z",
  scheduledAt: "2026-11-29T10:00:00Z",
  startedAt: "2026-11-29T10:00:00Z",
  finishedAt: "2026-11-29T10:00:00.2Z",
  retentionDays: null,
  removed: { vaults: 2, uploads: 1 },
  error: null,
};

const jobs: JobDefinition[] = [
  {
    key: "vault-retention",
    schedule: "hourly",
    enabled: true,
    pausedAt: null,
    nextRunAt: "2026-11-29T11:00:00Z",
    lastRun: finished,
    activeRun: null,
    retentionDays: null,
  },
  {
    key: "account-retention",
    schedule: "daily-03:00-utc",
    enabled: false,
    pausedAt: "2026-11-29T09:00:00Z",
    nextRunAt: null,
    lastRun: null,
    activeRun: null,
    retentionDays: 90,
  },
];

const calls: { method: string; url: string; body: unknown }[] = [];

const initialProviders: OidcProvider[] = [
  {
    id: "p1",
    name: "Example SSO",
    issuer: "https://id.example.com",
    clientId: "zara-web",
    clientSecretSet: true,
    enabled: true,
    accounts: 2,
  },
];
let providers: OidcProvider[] = initialProviders;

function ok(data: unknown) {
  return new Response(JSON.stringify({ status: "Success", message: "OK", data }), { status: 200 });
}

beforeAll(() => {
  // jsdom has no modal dialogs.
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
    this.removeAttribute("open");
  };
});

beforeEach(() => {
  calls.length = 0;
  providers = initialProviders;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const method = init.method ?? "GET";
      calls.push({ method, url, body: init.body ? JSON.parse(init.body as string) : undefined });
      if (url.startsWith("/api/v1/admin/users") && method === "GET")
        return ok({ items: users, page: { skip: 0, take: 200, total: users.length } });
      if (url === "/api/v1/admin/jobs") return ok({ jobs });
      if (url.startsWith("/api/v1/admin/job-runs"))
        return ok({ items: [finished], page: { skip: 0, take: 50, total: 1 } });
      if (url === "/api/v1/admin/jobs/vault-retention/run")
        return ok({
          run: { ...finished, id: 42, status: "queued", removed: {} },
          alreadyRunning: false,
        });
      if (url === "/api/v1/admin/jobs/account-retention")
        return ok({ job: { ...jobs[1], enabled: true, nextRunAt: "2026-11-30T03:00:00Z" } });
      if (url === "/api/v1/admin/settings")
        return ok(method === "PUT" ? calls.at(-1)?.body : settings);
      if (url === "/api/v1/admin/oidc-providers" && method === "GET")
        return ok({ providers, redirectUri: "https://zara.example/api/v1/auth/oidc/callback" });
      if (url.startsWith("/api/v1/admin/oidc-providers") && method === "POST") {
        const body = calls.at(-1)?.body as Record<string, unknown>;
        const created = {
          id: "p2",
          name: body.name as string,
          issuer: body.issuer as string,
          clientId: body.clientId as string,
          clientSecretSet: true,
          enabled: true,
          accounts: 0,
        };
        providers = [...providers, created];
        return ok({ provider: created });
      }
      if (url.startsWith("/api/v1/admin/oidc-providers/") && method === "PUT") {
        const body = calls.at(-1)?.body as { enabled: boolean };
        providers = providers.map((p) => (p.id === "p1" ? { ...p, enabled: body.enabled } : p));
        return ok({ provider: providers[0] });
      }
      if (url.startsWith("/api/v1/admin/oidc-providers/") && method === "DELETE") {
        providers = providers.filter((p) => p.id !== url.split("/").pop());
        return ok(null);
      }
      return ok({ user: users[0] });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("UsersPage", () => {
  it("lists pending registrations first and guards the last SuperAdmin", async () => {
    render(<UsersPage account={me} onSignOut={() => undefined} />);
    const rows = await screen.findAllByTestId("user-row");
    expect(rows[0]).toHaveAttribute("data-email", "user@example.test");
    expect(
      within(rows[0]).getByRole("button", { name: "Approve user@example.test" }),
    ).toBeEnabled();
    expect(within(rows[1]).getByText("(you)")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Role of admin@example.test" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Delete admin@example.test" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Disable admin@example.test" })).toBeDisabled();
  });

  it("approves a registration", async () => {
    render(<UsersPage account={me} onSignOut={() => undefined} />);
    await userEvent.click(await screen.findByRole("button", { name: "Approve user@example.test" }));
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "POST",
        url: "/api/v1/admin/users/u2/approve",
        body: undefined,
      }),
    );
    expect(await screen.findByText("user@example.test approved.")).toBeInTheDocument();
  });

  it("rejects a registration only after the confirmation", async () => {
    render(<UsersPage account={me} onSignOut={() => undefined} />);
    await userEvent.click(await screen.findByRole("button", { name: "Reject user@example.test" }));
    const dialog = screen.getByRole("dialog", { name: "Reject this registration?" });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await userEvent.click(within(dialog).getByRole("button", { name: "Reject" }));
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "DELETE",
        url: "/api/v1/admin/users/u2",
        body: undefined,
      }),
    );
  });

  it("shows the temporary password of a new user once", async () => {
    admin.createUserWithTemporaryPassword.mockResolvedValue({
      user: row({ id: "u3", email: "new@example.test", lastAdministrator: false }),
      temporaryPassword: "Abcdefgh12345678",
    });
    render(<UsersPage account={me} onSignOut={() => undefined} />);
    await userEvent.type(await screen.findByLabelText("Email of the new user"), "new@example.test");
    await userEvent.selectOptions(screen.getByLabelText("Role of the new user"), "SuperAdmin");
    await userEvent.click(screen.getByRole("button", { name: "Add user" }));
    expect(await screen.findByTestId("temporary-password")).toHaveTextContent("Abcdefgh12345678");
    expect(admin.createUserWithTemporaryPassword).toHaveBeenCalledWith(
      "new@example.test",
      "SuperAdmin",
    );
    await userEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByTestId("temporary-password")).not.toBeInTheDocument();
  });

  it("explains that a reset deletes the vaults before doing it", async () => {
    admin.resetUserPassword.mockResolvedValue({
      user: users[0],
      temporaryPassword: "Zyxwvuts98765432",
    });
    const other = { ...me, id: "someone-else" };
    render(<UsersPage account={other} onSignOut={() => undefined} />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Reset password admin@example.test" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Reset this password?" });
    expect(dialog).toHaveTextContent("Their current vaults can't be recovered and are deleted.");
    await userEvent.click(within(dialog).getByRole("button", { name: "Reset and delete vaults" }));
    expect(await screen.findByTestId("temporary-password")).toHaveTextContent("Zyxwvuts98765432");
    expect(screen.getByText(/Their existing vaults were deleted/)).toBeInTheDocument();
    expect(admin.resetUserPassword).toHaveBeenCalledWith("u1");
  });
});

describe("SettingsPage — single sign-on", () => {
  it("lists providers with their switch and shows the redirect URI to copy", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    expect(await screen.findByText("https://id.example.com")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "Enable Example SSO" })).toBeChecked();
    expect(screen.getByText("2 accounts")).toBeInTheDocument();
    expect(screen.getByTestId("sso-redirect-uri")).toHaveTextContent(
      "https://zara.example/api/v1/auth/oidc/callback",
    );
  });

  it("adds a provider, sending the secret once and never showing it", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    await screen.findByText("https://id.example.com");
    await userEvent.type(screen.getByLabelText("Name on the button"), "Company SSO");
    await userEvent.type(screen.getByLabelText("Issuer URL"), "https://login.example.org");
    await userEvent.type(screen.getByLabelText("Client ID"), "zara");
    await userEvent.type(screen.getByLabelText("Client secret"), "top-secret-value");
    await userEvent.click(screen.getByRole("button", { name: "Add provider" }));
    expect(await screen.findByText("Company SSO added.")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({
      name: "Company SSO",
      issuer: "https://login.example.org",
      clientId: "zara",
      clientSecret: "top-secret-value",
      enabled: true,
    });
    expect(screen.getByLabelText("Client secret")).toHaveValue("");
    expect(document.body).not.toHaveTextContent("top-secret-value");
  });

  it("disables a provider without touching its secret, and removes one after confirming", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    await userEvent.click(await screen.findByRole("switch", { name: "Enable Example SSO" }));
    await waitFor(() =>
      expect(screen.getByRole("switch", { name: "Enable Example SSO" })).not.toBeChecked(),
    );
    const put = calls.find((c) => c.method === "PUT" && c.url.includes("oidc-providers"));
    expect(put?.body).toEqual({
      name: "Example SSO",
      issuer: "https://id.example.com",
      clientId: "zara-web",
      enabled: false,
    });
    await userEvent.click(screen.getByRole("button", { name: "Remove Example SSO" }));
    const dialog = screen.getByRole("dialog", { name: "Remove this provider?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove provider" }));
    expect(await screen.findByText("No provider configured.")).toBeInTheDocument();
  });
});

describe("SettingsPage", () => {
  it("shows the Registration, Limits and Retention cards", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    expect(await screen.findByRole("region", { name: "Registration" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Limits" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Retention" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Single sign-on (OIDC)" })).toBeInTheDocument();
    expect(screen.getAllByRole("region")).toHaveLength(4);
    await waitFor(() => expect(screen.getByLabelText("Default vault lifetime")).toHaveValue(5));
    expect(screen.getByLabelText(/Longest vault lifetime/)).toHaveValue(168);
    expect(screen.getByLabelText(/Delete accounts not signed in for/)).toHaveValue(90);
    await waitFor(() => expect(screen.getByLabelText("Text item")).toHaveValue(4));
    expect(screen.getByLabelText("File")).toHaveValue(2048);
    expect(screen.getByLabelText("Vault, total")).toHaveValue(10);
  });

  it("sends every setting back, in bytes, keeping those it does not show", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    const text = await screen.findByLabelText("Text item");
    await waitFor(() => expect(text).toHaveValue(4));
    await userEvent.clear(text);
    await userEvent.type(text, "8");
    await userEvent.click(
      screen.getByRole("switch", { name: /Approve new registrations automatically/ }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Save settings" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      ...settings,
      registration: { autoApprove: true },
      limits: { ...settings.limits, textItemBytes: 8 * 1024 * 1024 },
    });
  });
});

describe("SettingsPage retention", () => {
  it("sends the retention values it shows", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    const days = await screen.findByLabelText(/Delete accounts not signed in for/);
    await waitFor(() => expect(days).toHaveValue(90));
    await userEvent.clear(days);
    await userEvent.type(days, "30");
    await userEvent.click(screen.getByRole("button", { name: "Save settings" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      ...settings,
      accounts: { retentionDays: 30 },
    });
  });
});

describe("JobsPage", () => {
  it("shows both jobs with their schedule and the run history", async () => {
    render(<JobsPage account={me} onSignOut={() => undefined} />);
    const cards = await screen.findAllByTestId("job-card");
    expect(cards).toHaveLength(2);
    expect(within(cards[0]).getByRole("heading", { name: "Vault retention" })).toBeInTheDocument();
    expect(within(cards[0]).getByText("Every hour")).toBeInTheDocument();
    expect(within(cards[1]).getByTestId("next-run")).toHaveTextContent("paused");
    expect(within(cards[1]).getByText(/not signed in for 90 days/)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "Enable Account retention" })).not.toBeChecked();
    const row = await screen.findByTestId("run-row");
    expect(row).toHaveTextContent("Vault retention — delete expired vaults");
    expect(row).toHaveTextContent("Succeeded");
    expect(within(row).getByTestId("run-removed")).toHaveTextContent(
      "2 vaults, 1 abandoned upload",
    );
    expect(within(row).getByRole("link", { name: "Open run 41" })).toHaveAttribute(
      "href",
      "/jobs/runs/41",
    );
  });

  it("runs a job now and resumes a paused one", async () => {
    render(<JobsPage account={me} onSignOut={() => undefined} />);
    const cards = await screen.findAllByTestId("job-card");
    await userEvent.click(within(cards[0]).getByRole("button", { name: "Run now" }));
    expect(await screen.findByText("Run #42 started.")).toBeInTheDocument();
    expect(calls).toContainEqual({
      method: "POST",
      url: "/api/v1/admin/jobs/vault-retention/run",
      body: undefined,
    });
    await userEvent.click(screen.getByRole("switch", { name: "Enable Account retention" }));
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "PUT",
        url: "/api/v1/admin/jobs/account-retention",
        body: { enabled: true },
      }),
    );
  });
});
