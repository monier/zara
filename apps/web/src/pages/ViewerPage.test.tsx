import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ViewerPage from "./ViewerPage";

// The viewer page before any key work: what the address decides, and the typed-ID checks that
// need no request. The flows with the server are covered end to end (e2e slice Sharing).

beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response("{}", { status: 500 })),
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("ViewerPage", () => {
  it("asks for the vault ID when the address has no fragment", async () => {
    window.history.replaceState(null, "", "/v");
    await act(async () => {
      render(<ViewerPage />);
    });
    expect(screen.getByRole("heading", { name: "Open a vault" })).toBeInTheDocument();
    expect(screen.getByLabelText("Vault ID")).toHaveAttribute("maxlength", "12");
    expect(fetch).not.toHaveBeenCalled();
  });

  it("shows the unavailable screen for a malformed fragment, without a request", async () => {
    window.history.replaceState(null, "", "/v#not-an-id!");
    await act(async () => {
      render(<ViewerPage />);
    });
    expect(screen.getByRole("heading", { name: "This link isn't available" })).toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });

  it("keeps only the allowed characters and refuses a malformed typed ID without a request", async () => {
    window.history.replaceState(null, "", "/v");
    const user = userEvent.setup();
    await act(async () => {
      render(<ViewerPage />);
    });
    await user.type(screen.getByLabelText("Vault ID"), "ab c!d-");
    expect(screen.getByLabelText("Vault ID")).toHaveValue("abcd-");
    await user.type(screen.getByLabelText("Password"), "ab1*c");
    expect(screen.getByLabelText("Password")).toHaveValue("AB1C");
    await user.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "That vault isn't available. Check the ID.",
    );
    expect(fetch).not.toHaveBeenCalled();
  });
});
