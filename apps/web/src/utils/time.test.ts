import { describe, expect, it } from "vitest";
import { errorMessage, formatBytes } from "../strings";
import { formatTimeLeft } from "./time";

describe("formatTimeLeft", () => {
  it("shows the two largest units, as the mockup does", () => {
    expect(formatTimeLeft(5 * 3600_000 - 1000)).toBe("4h 59m");
    expect(formatTimeLeft(7 * 86400_000)).toBe("7d 0h");
    expect(formatTimeLeft(65_000)).toBe("1m 5s");
    expect(formatTimeLeft(9_000)).toBe("9s");
    expect(formatTimeLeft(-1)).toBe("0s");
  });
});

describe("limit messages", () => {
  it("carry the limit the server sent", () => {
    expect(errorMessage("TEXT_TOO_LARGE", { limit: 4 * 1024 ** 2 })).toBe(
      "A text block can hold at most 4 MiB.",
    );
    expect(errorMessage("TOO_MANY_ITEMS", { limit: 100 })).toBe(
      "A vault can hold at most 100 items.",
    );
    expect(errorMessage("VAULT_TOO_LARGE", { limit: 10 * 1024 ** 3 })).toBe(
      "A vault can hold at most 10 GiB in total.",
    );
    expect(errorMessage("LIFETIME_TOO_LONG", { limit: 168 })).toBe(
      "A vault can last at most 168 hours after its creation.",
    );
    expect(formatBytes(1500)).toBe("1500 bytes");
    expect(errorMessage("PASSWORD_CHANGE_REQUIRED")).toBe(
      "Choose a new password before you continue.",
    );
  });
});
