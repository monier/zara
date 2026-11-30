import { expect, type Locator, type Page } from "@playwright/test";

/** The vault list and the owner's vault page (mockup tabs "Vaults" and "Vault (owner)"). */
export class VaultPage {
  readonly newVault: Locator;
  readonly rows: Locator;
  readonly name: Locator;
  readonly shareLink: Locator;
  readonly shareLinkId: Locator;
  readonly sharePassword: Locator;
  readonly saveState: Locator;
  readonly blocks: Locator;
  readonly addText: Locator;
  readonly expiry: Locator;
  readonly expiresIn: Locator;
  readonly deleteVault: Locator;
  readonly confirmDelete: Locator;
  readonly back: Locator;
  readonly error: Locator;
  readonly unavailable: Locator;
  readonly filesBlock: Locator;
  readonly dropArea: Locator;
  readonly fileInput: Locator;
  readonly filesMessage: Locator;
  readonly failedTotal: Locator;

  constructor(private readonly page: Page) {
    this.newVault = page.getByRole("button", { name: "New vault" }).first();
    this.rows = page.getByTestId("vault-row");
    this.name = page.getByLabel("Vault name");
    this.shareLink = page.getByTestId("share-link");
    this.shareLinkId = page.getByTestId("share-link-id");
    this.sharePassword = page.getByTestId("share-password");
    this.saveState = page.getByTestId("save-state");
    this.blocks = page.getByTestId("text-block");
    this.addText = page.getByRole("button", { name: "+ Text" });
    this.expiry = page.getByLabel("Change expiry");
    this.expiresIn = page.getByTestId("expires-in");
    this.deleteVault = page.getByRole("button", { name: "Delete vault now" });
    this.confirmDelete = page.getByRole("dialog").getByRole("button", { name: "Delete vault" });
    this.back = page.getByRole("link", { name: "Back to vaults" });
    this.error = page.getByRole("alert");
    this.unavailable = page.getByRole("heading", { name: "This vault is no longer available." });
    this.filesBlock = page.getByRole("region", { name: "Files" });
    this.dropArea = page.getByTestId("drop-area");
    this.fileInput = page.getByLabel("Choose files to upload");
    this.filesMessage = this.filesBlock.getByTestId("files-message");
    this.failedTotal = page.getByTestId("failed-total");
  }

  /** The row of file `name` in the Files block. */
  fileRow(name: string): Locator {
    return this.filesBlock.getByTestId("file-row").filter({ hasText: name });
  }

  /** The editable area of text block `n` (1-based). */
  editor(n: number): Locator {
    return this.page.getByRole("textbox", { name: `Text block ${n}` });
  }

  /** A formatting button of text block `n`. */
  tool(n: number, name: string): Locator {
    return this.page
      .getByRole("region", { name: `Text block ${n}` })
      .getByRole("toolbar", { name: "Formatting" })
      .getByRole("button", { name, exact: true });
  }

  /** Creates a vault from the list with one click and waits until its page shows the link. */
  async create(): Promise<string> {
    await this.newVault.click();
    await expect(this.shareLink).toBeVisible({ timeout: 30_000 });
    await expect(this.editor(1)).toBeVisible();
    return new URL(this.page.url()).pathname.split("/").pop() ?? "";
  }

  /** Waits until every change is saved. */
  async saved(): Promise<void> {
    await expect(this.saveState).toHaveText("Saved", { timeout: 10_000 });
  }

  /**
   * Checks that the whole link can be read: nothing is cut off, its ID stays on one line, and
   * selecting it by hand gives exactly the link.
   */
  async expectLinkInFull(): Promise<void> {
    await this.shareLink.scrollIntoViewIfNeeded();
    const shown = await this.shareLink.evaluate((element) => {
      const id = element.querySelector('[data-testid="share-link-id"]')!;
      const box = element.getBoundingClientRect();
      const idBox = id.getBoundingClientRect();
      const selection = window.getSelection()!;
      selection.selectAllChildren(element);
      const selected = selection.toString();
      selection.removeAllRanges();
      return {
        cutOff: element.scrollWidth > element.clientWidth,
        ellipsis: getComputedStyle(element).textOverflow === "ellipsis",
        idInside: idBox.left >= box.left && idBox.right <= box.right,
        idLines: Math.round(idBox.height / parseFloat(getComputedStyle(id).lineHeight)),
        onScreen: box.left >= 0 && box.right <= document.documentElement.clientWidth,
        selectedIsLink: selected === element.textContent,
      };
    });
    expect(shown).toEqual({
      cutOff: false,
      ellipsis: false,
      idInside: true,
      idLines: 1,
      onScreen: true,
      selectedIsLink: true,
    });
  }

  /** The vault ID shown in the link, hyphens included: they are part of it. */
  async vaultId(): Promise<string> {
    const link = (await this.shareLink.textContent()) ?? "";
    return link.split("#")[1];
  }
}
