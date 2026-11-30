import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App, { allowedPath } from "./App";
import type { Account } from "./services/api/auth";
import { ApiError } from "./services/api/client";

const account = vi.hoisted(() => ({
  restoreSession: vi.fn(),
  registerAccount: vi.fn(),
  signIn: vi.fn(),
  signOut: vi.fn(),
  changePassword: vi.fn(),
  forgetKeys: vi.fn(),
  MIN_PASSWORD_LENGTH: 12,
}));
vi.mock("./services/account", () => account);

const config = {
  instanceSalt: "AAAAAAAAAAAAAAAAAAAAAA",
  kdfParams: {},
  ssoProviders: [],
  hasAccounts: true,
  autoApprove: false,
};

function user(overrides: Partial<Account> = {}): Account {
  return {
    id: "u1",
    email: "jane.doe@example.com",
    role: "Standard",
    status: "active",
    authMethod: "password",
    mustChangePassword: false,
    permissions: ["Vault-Read", "Vault-Write"],
    kdfSalt: "",
    kdfParams: { algorithm: "argon2id", memoryKiB: 65536, iterations: 3, parallelism: 1 },
    wrappedAccountKey: "",
    ...overrides,
  };
}

function setConfig(value: typeof config) {
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(JSON.stringify({ status: "Success", message: "OK", data: value }), {
          status: 200,
        }),
    ),
  );
}

beforeEach(() => {
  window.history.replaceState(null, "", "/");
  setConfig(config);
  account.restoreSession.mockResolvedValue({ kind: "signedOut" });
  account.signOut.mockResolvedValue(undefined);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("allowedPath (route guard)", () => {
  it("keeps a signed-out visitor on sign in or register", () => {
    expect(allowedPath({ status: "signedOut" }, "/")).toBe("/signin");
    expect(allowedPath({ status: "signedOut" }, "/register")).toBe("/register");
  });

  it("holds a pending account on the waiting screen, whatever it asks for", () => {
    for (const path of ["/", "/vaults/abc", "/signin"]) {
      expect(
        allowedPath(
          {
            status: "signedIn",
            locked: false,
            account: user({ status: "pending", permissions: [] }),
          },
          path,
        ),
      ).toBe("/pending");
    }
  });

  it("forces the password change first", () => {
    expect(
      allowedPath(
        { status: "signedIn", locked: false, account: user({ mustChangePassword: true }) },
        "/",
      ),
    ).toBe("/change-password");
  });

  it("keeps the administration for Global-ReadWrite", () => {
    const admin = user({ role: "SuperAdmin", permissions: ["Global-ReadWrite"] });
    for (const path of ["/users", "/settings"]) {
      expect(allowedPath({ status: "signedIn", locked: false, account: user() }, path)).toBe("/");
      expect(allowedPath({ status: "signedIn", locked: false, account: admin }, path)).toBe(path);
    }
  });

  it("holds a single sign-on account without its key here on the passphrase screen", () => {
    const sso = user({ authMethod: "oidc" });
    for (const path of ["/", "/vaults/abc", "/settings"]) {
      expect(allowedPath({ status: "signedIn", locked: true, account: sso }, path)).toBe("/unlock");
    }
    expect(allowedPath({ status: "signedIn", locked: false, account: sso }, "/unlock")).toBe("/");
    expect(
      allowedPath(
        {
          status: "signedIn",
          locked: true,
          account: user({ authMethod: "oidc", status: "pending" }),
        },
        "/unlock",
      ),
    ).toBe("/pending");
  });

  it("sends an active owner from the account screens to the vault list", () => {
    expect(allowedPath({ status: "signedIn", locked: false, account: user() }, "/signin")).toBe(
      "/",
    );
    expect(allowedPath({ status: "signedIn", locked: false, account: user() }, "/")).toBe("/");
  });
});

describe("App", () => {
  it("shows the product name as the page heading inside the main landmark", async () => {
    render(<App />);
    const heading = await screen.findByRole("heading", { level: 1, name: "Zara" });
    expect(screen.getByRole("main")).toContainElement(heading);
  });

  it("opens sign in for a signed-out visitor, with Register as a second tab", async () => {
    render(<App />);
    expect(await screen.findByRole("tab", { name: "Sign in", selected: true })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/signin");
  });

  it("shows the first-account wording on an empty instance", async () => {
    setConfig({ ...config, hasAccounts: false });
    window.history.replaceState(null, "", "/register");
    render(<App />);
    expect(
      await screen.findByText(/first account on this instance becomes its administrator/),
    ).toBeInTheDocument();
    expect(screen.getByText(/can't be recovered/)).toBeInTheDocument();
  });

  it("switches tabs with the arrow keys", async () => {
    render(<App />);
    const signInTab = await screen.findByRole("tab", { name: "Sign in" });
    signInTab.focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Register", selected: true })).toHaveFocus();
    expect(window.location.pathname).toBe("/register");
  });

  it("refuses a password shorter than 12 characters and two different passwords", async () => {
    window.history.replaceState(null, "", "/register");
    render(<App />);
    await userEvent.type(await screen.findByLabelText("Email"), "jane.doe@example.com");
    await userEvent.type(screen.getByLabelText("Password"), "short pass1");
    await userEvent.type(screen.getByLabelText("Repeat password"), "short pass1");
    // Bypass native constraint validation to exercise the app's own check.
    screen.getByLabelText("Password").removeAttribute("minlength");
    await userEvent.click(screen.getByRole("button", { name: "Register" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Use at least 12 characters.");

    await userEvent.type(screen.getByLabelText("Password"), "-and-more");
    await userEvent.click(screen.getByRole("button", { name: "Register" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The two passwords are different.");
    expect(account.registerAccount).not.toHaveBeenCalled();
  });

  it("shows the uniform message when sign-in fails", async () => {
    account.signIn.mockRejectedValue(new ApiError(401, "INVALID_CREDENTIALS", "x"));
    render(<App />);
    await userEvent.type(await screen.findByLabelText("Email"), "jane.doe@example.com");
    await userEvent.type(screen.getByLabelText("Password"), "wrong password!");
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The email or password is incorrect.",
    );
  });

  it("lands a pending registration on Waiting for approval", async () => {
    account.registerAccount.mockResolvedValue(user({ status: "pending", permissions: [] }));
    window.history.replaceState(null, "", "/register");
    render(<App />);
    await userEvent.type(await screen.findByLabelText("Email"), "jane.doe@example.com");
    await userEvent.type(screen.getByLabelText("Password"), "correct horse battery");
    await userEvent.type(screen.getByLabelText("Repeat password"), "correct horse battery");
    await userEvent.click(screen.getByRole("button", { name: "Register" }));
    expect(
      await screen.findByRole("heading", { name: "Waiting for approval" }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/pending");
  });

  it("restores a signed-in owner onto the vault list with their email and Sign out", async () => {
    account.restoreSession.mockResolvedValue({ kind: "signedIn", account: user() });
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Vaults" })).toBeInTheDocument();
    expect(screen.getByText("jane.doe@example.com")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(window.location.pathname).toBe("/signin"));
    expect(account.signOut).toHaveBeenCalled();
  });

  it("shows Users with the pending count and Settings to an administrator only", async () => {
    setConfig({ items: [], page: { skip: 0, take: 1, total: 3 } } as unknown as typeof config);
    account.restoreSession.mockResolvedValue({
      kind: "signedIn",
      account: user({ role: "SuperAdmin", permissions: ["Global-ReadWrite"] }),
    });
    render(<App />);
    expect(await screen.findByRole("link", { name: "Users, 3 pending" })).toHaveAttribute(
      "href",
      "/users",
    );
    expect(screen.getByRole("link", { name: "Settings" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Jobs" })).toHaveAttribute("href", "/jobs");
  });

  it("shows no administration link to a standard member", async () => {
    account.restoreSession.mockResolvedValue({ kind: "signedIn", account: user() });
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Vaults" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Users/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Jobs" })).not.toBeInTheDocument();
  });

  it("asks to sign in again when the account key is missing on this device", async () => {
    account.restoreSession.mockResolvedValue({ kind: "locked" });
    render(<App />);
    expect(await screen.findByText(/Sign in again to unlock/)).toBeInTheDocument();
  });

  it("forces a flagged account through the password change", async () => {
    account.restoreSession.mockResolvedValue({
      kind: "signedIn",
      account: user({ mustChangePassword: true }),
    });
    account.changePassword.mockResolvedValue(user());
    render(<App />);
    await userEvent.type(await screen.findByLabelText("Current password"), "temporary-pass-16");
    await userEvent.type(screen.getByLabelText("New password"), "correct horse battery");
    await userEvent.type(screen.getByLabelText("Repeat new password"), "correct horse battery");
    await userEvent.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("heading", { name: "Vaults" })).toBeInTheDocument();
    expect(account.changePassword).toHaveBeenCalledWith(
      expect.objectContaining({ mustChangePassword: true }),
      "temporary-pass-16",
      "correct horse battery",
    );
  });

  it("keeps the viewer address out of the owner app", async () => {
    await act(async () => {
      window.history.replaceState(null, "", "/v");
      render(<App />);
    });
    // Without a fragment, the viewer asks for the vault ID; the owner app never starts.
    expect(
      await screen.findByRole("heading", { level: 1, name: "Open a vault" }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Vault ID")).toBeInTheDocument();
    expect(account.restoreSession).not.toHaveBeenCalled();
  });
});
