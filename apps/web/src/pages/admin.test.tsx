import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { AdminUser, InstanceSettings } from "../services/api/admin";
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

const calls: { method: string; url: string; body: unknown }[] = [];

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
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const method = init.method ?? "GET";
      calls.push({ method, url, body: init.body ? JSON.parse(init.body as string) : undefined });
      if (url.startsWith("/api/v1/admin/users") && method === "GET")
        return ok({ items: users, page: { skip: 0, take: 200, total: users.length } });
      if (url === "/api/v1/admin/settings")
        return ok(method === "PUT" ? calls.at(-1)?.body : settings);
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

describe("SettingsPage", () => {
  it("shows the Registration and Limits cards only", async () => {
    render(<SettingsPage account={me} onSignOut={() => undefined} />);
    expect(await screen.findByRole("region", { name: "Registration" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Limits" })).toBeInTheDocument();
    expect(screen.getAllByRole("region")).toHaveLength(2);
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
