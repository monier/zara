/**
 * Every user-facing string of the app, in one module (English only — deviation D-6 in the root
 * AGENTS.md). Components read from here; they never hard-code text.
 */
export const strings = {
  appName: "Zara",
  loading: "Loading…",

  auth: {
    tabsLabel: "Sign in or register",
    signInTab: "Sign in",
    registerTab: "Register",
    email: "Email",
    password: "Password",
    repeatPassword: "Repeat password",
    signIn: "Sign in",
    signingIn: "Signing in…",
    register: "Register",
    registering: "Registering…",
    notice: "Your password never leaves this device and can't be recovered.",
    firstAccount: "The first account on this instance becomes its administrator.",
    approvalNeeded: "An administrator approves new registrations.",
    passwordTooShort: (min: number) => `Use at least ${min} characters.`,
    passwordsDiffer: "The two passwords are different.",
    locked: "Sign in again to unlock your vaults on this device.",
  },

  pending: {
    title: "Waiting for approval",
    body: (email: string) =>
      `Your registration for ${email} was received. You can sign in once an administrator approves it.`,
    back: "Back to sign in",
  },

  changePassword: {
    title: "Choose a new password",
    body: "Your password was set by an administrator. Choose your own before you continue. It never leaves this device and can't be recovered.",
    current: "Current password",
    next: "New password",
    repeat: "Repeat new password",
    submit: "Change password",
    submitting: "Changing…",
  },

  header: {
    nav: "Main",
    vaults: "Vaults",
    users: "Users",
    settings: "Settings",
    pending: (n: number) => `${n} pending`,
    signOut: "Sign out",
  },

  users: {
    title: "Users",
    tableLabel: "Accounts",
    columns: {
      email: "Email",
      role: "Role",
      status: "Status",
      method: "Sign-in",
      lastSignIn: "Last sign-in",
      actions: "Actions",
    },
    you: "(you)",
    never: "Never",
    statuses: { pending: "Pending", active: "Active", disabled: "Disabled" } as Record<
      string,
      string
    >,
    methods: { password: "Password", oidc: "SSO" } as Record<string, string>,
    roleOf: (email: string) => `Role of ${email}`,
    newEmail: "Email of the new user",
    newRole: "Role of the new user",
    newEmailPlaceholder: "user@example.test",
    add: "Add user",
    adding: "Adding…",
    approve: "Approve",
    reject: "Reject",
    resetPassword: "Reset password",
    disable: "Disable",
    enable: "Enable",
    delete: "Delete",
    loadMore: "Load more",
    approved: (email: string) => `${email} approved.`,
    rejected: (email: string) => `The registration of ${email} was rejected.`,
    deleted: (email: string) => `${email} was deleted.`,
    updated: (email: string) => `${email} was updated.`,
    temporaryPassword: "Temporary password for",
    temporaryNotice: "Shown once. They must change it at first sign-in.",
    temporaryReset: "Their existing vaults were deleted.",
    copy: "Copy",
    copied: "Copied.",
    done: "Done",
    hint: "SuperAdmin holds Global-ReadWrite. Standard holds Vault-Read and Vault-Write on their own vaults. Nobody but the owner and the people they share with can read a vault.",
    confirmCancel: "Cancel",
    confirmReject: {
      title: "Reject this registration?",
      body: (email: string) => `The registration of ${email} is deleted.`,
      action: "Reject",
    },
    confirmDelete: {
      title: "Delete this account?",
      body: (email: string) =>
        `${email} is deleted with all of their vaults. This can't be undone.`,
      action: "Delete account",
    },
    confirmReset: {
      title: "Reset this password?",
      body: (email: string) =>
        `${email} gets a new temporary password. Their current vaults can't be recovered and are deleted. They are signed out everywhere.`,
      action: "Reset and delete vaults",
    },
  },

  settings: {
    title: "Settings",
    registration: "Registration",
    autoApprove: "Approve new registrations automatically",
    autoApproveHint: "Off: a SuperAdmin approves each one.",
    registrationRate: "Registrations per IP address",
    registrationRateValue: "5 per hour",
    limits: "Limits",
    textItem: "Text item",
    file: "File",
    vault: "Vault, total",
    items: "Items per vault",
    units: { mib: "MiB", gib: "GiB", items: "items" },
    save: "Save settings",
    saving: "Saving…",
    saved: "Saved.",
  },

  vaults: {
    title: "Vaults",
    empty: "No vaults yet.",
    newVault: "New vault",
    creating: "Creating…",
    emptyHint:
      "A vault gets a link and a password right away. It expires on its own unless you change it.",
    listLabel: "Your vaults",
    items: (n: number) => `${n} item${n === 1 ? "" : "s"}`,
    unreadable: "Unreadable vault",
    open: (name: string) => `Open ${name}`,
    failed: (n: number) => `${n} failed attempts`,
  },

  vault: {
    back: "← Vaults",
    backLabel: "Back to vaults",
    name: "Vault name",
    loading: "Opening the vault…",
    unavailable: "This vault is no longer available.",
    unavailableHint: "It may have expired or been deleted.",
    blocksLabel: "Content",
    textBlock: (n: number) => `Text block ${n}`,
    placeholder: "Write something…",
    addText: "+ Text",
    remove: "Remove",
    removeLabel: (n: number) => `Remove text block ${n}`,
    moveUp: "↑",
    moveUpLabel: (n: number) => `Move text block ${n} up`,
    moveDown: "↓",
    moveDownLabel: (n: number) => `Move text block ${n} down`,
    noBlocks: "No blocks yet. Add one below.",
    toolbar: "Formatting",
    tools: {
      bold: "Bold",
      italic: "Italic",
      underline: "Underline",
      heading: "Heading",
      bulletList: "Bulleted list",
      orderedList: "Numbered list",
      code: "Code",
      link: "Link",
    },
    linkPrompt: "Link address (https://, http:// or mailto:)",
    linkAddress: "Link address",
    linkApply: "Apply",
    linkRemove: "Remove link",
    linkCancel: "Cancel",
    linkInvalid: "Use an address starting with https://, http:// or mailto:.",
    saving: "Saving…",
    saved: "Saved",
    saveFailed: "Not saved. Retrying…",
    side: "Sharing",
    link: "Link",
    copy: "Copy",
    copyLink: "Copy link",
    copyPassword: "Copy password",
    copied: (what: string) => `${what} copied.`,
    linkHint: "Short enough to type. Hyphens are optional.",
    password: "Password",
    rotate: "Rotate",
    rotateTitle: "Generate a new password",
    rotating: "Changing the password…",
    rotated: "New password generated.",
    openAsViewer: "Open as viewer",
    autoRotated: "Password changed automatically",
    autoRotatedHint: " after 20 failed attempts. Viewers need the new password.",
    autoRotatedOk: "OK",
    warning: (n: number) => `${n} failed password attempts`,
    warningHint: " on this vault. If that's unexpected, change the password.",
    changePassword: "Change password",
    dismiss: "Dismiss",
    banners: "Notices",
    passwordHint: "Send the link and the password separately.",
    expires: "Expires",
    deletedIn: (left: string) => `Deleted in ${left}`,
    changeExpiry: "Change expiry",
    expiryChoose: "Change…",
    expiryIn: (label: string) => `In ${label}`,
    expiryLatest: (when: string) => `Latest allowed (${when})`,
    expiryChanged: "Expiry changed.",
    durations: {
      1: "1 hour",
      5: "5 hours",
      12: "12 hours",
      24: "1 day",
      72: "3 days",
    } as Record<number, string>,
    viewingNow: "Viewing now",
    failedAttempts: "Failed attempts",
    onThisPassword: "On this password",
    delete: "Delete vault now",
    confirmDelete: {
      title: "Delete this vault?",
      body: "The vault, its link and everything in it are deleted for everyone at once. This can't be undone.",
      action: "Delete vault",
    },
    cancel: "Cancel",
  },

  files: {
    title: "Files",
    drop: "Drop files here or ",
    browse: "browse",
    browseLabel: "Choose files to upload",
    hint: (limit: string) => `Up to ${limit} per file`,
    uploading: "uploading…",
    uploadingLabel: (name: string) => `Uploading ${name}`,
    progress: (done: number, total: number) => `${Math.round((done / Math.max(total, 1)) * 100)}%`,
    unfinished: "Unfinished — drop the same file again to resume",
    retrying: "Connection lost. Retrying…",
    failed: "Upload stopped.",
    retry: "Retry",
    retryLabel: (name: string) => `Retry uploading ${name}`,
    remove: "Remove",
    removeLabel: (name: string) => `Remove ${name}`,
    download: "Download",
    downloadLabel: (name: string) => `Download ${name}`,
    downloading: (percent: string) => `Downloading ${percent}`,
    cancel: "Cancel",
    cancelLabel: (name: string) => `Cancel the download of ${name}`,
    cancelled: "Download cancelled. Nothing was saved.",
    saved: (name: string) => `${name} downloaded.`,
    tooLarge: (name: string, limit: string) => `${name} is larger than ${limit}.`,
    tampered: "This file did not pass verification. Nothing was saved.",
    downloadFailed: "The download failed. Nothing was saved.",
    unsupported:
      "This browser can't save a file this large safely. Open the link in a recent Chrome, Edge or Firefox.",
    unreadable: "Unreadable file",
    empty: "No files yet.",
    resumed: (name: string) => `Resuming ${name}.`,
    notSame: (name: string) =>
      `${name} is not the file that was being uploaded. Uploading it from the start.`,
    uploaded: (name: string) => `${name} uploaded.`,
  },

  viewer: {
    openTitle: "Open a vault",
    vaultLabel: (id: string) => `Vault ${id}`,
    vaultIdField: "Vault ID",
    passwordField: "Password",
    open: "Open",
    opening: "Opening…",
    unavailable: "This link isn't available",
    unavailableHint: "It may have expired or been removed.",
    typedUnavailable: "That vault isn't available. Check the ID.",
    wrongWait: (seconds: number, left: number) =>
      `Wrong password. Try again in ${seconds}s. ${left} attempt${left === 1 ? "" : "s"} left today.`,
    attemptsLeft: (left: number) => `${left} attempt${left === 1 ? "" : "s"} left today.`,
    locked: (left: string) => `Too many attempts. Try again in ${left}.`,
    paused: "This vault's password is being changed. Ask the sender for the new one.",
    rotated: "The password was changed. Ask the sender for the new one.",
    passwordShape: "The password has 6 letters or digits.",
    live: "Live",
    expiresIn: (left: string) => ` · expires in ${left}`,
    empty: "Nothing here yet.",
    unreadable: "This block could not be read.",
    content: "Content",
  },

  /** Messages for API error codes (runner api-conventions → Frontend translation requirement). */
  errors: {
    INVALID_CREDENTIALS: "The email or password is incorrect.",
    CURRENT_PASSWORD_INCORRECT: "The current password is incorrect.",
    CONFLICT: "An account with this email already exists. Sign in instead.",
    TOO_MANY_REQUESTS: "Too many attempts from this address. Please wait and try again.",
    VALIDATION_ERROR: "Some of the details are not valid.",
    BAD_REQUEST: "The request was not understood.",
    UNAUTHORIZED: "Your session ended. Please sign in again.",
    FORBIDDEN: "You do not have access to this.",
    NOT_FOUND: "This was not found.",
    METHOD_NOT_ALLOWED: "This action is not allowed.",
    UNPROCESSABLE_ENTITY: "This could not be done.",
    SERVICE_UNAVAILABLE: "The service is starting. Please try again in a moment.",
    NETWORK_ERROR: "The service could not be reached. Check your connection.",
    INTERNAL_SERVER_ERROR: "Something went wrong. Please try again.",
    LAST_ADMINISTRATOR:
      "This is the last active SuperAdmin: it cannot be demoted, disabled or deleted.",
    OWN_ACCOUNT: "You cannot delete, disable or reset your own account here.",
    NOT_PENDING: "This account is not waiting for approval.",
    ACCOUNT_PENDING: "Approve or reject this registration first.",
    NOT_PASSWORD_ACCOUNT: "This account does not sign in with a password.",
    EMAIL_TAKEN: "Another account already has this email.",
    PASSWORD_CHANGE_REQUIRED: "Choose a new password before you continue.",
    TAG_TAKEN: "This link was already taken. Please try again.",
    ITEM_EXISTS: "This block exists already.",
    REVISION_CONFLICT: "This block changed elsewhere meanwhile.",
    ITEM_ORDER_MISMATCH: "The blocks changed elsewhere meanwhile.",
    EXPIRY_IN_PAST: "The expiry must be in the future.",
    MISSING_ACCOUNT_KEY: "Sign in again to unlock your vaults on this device.",
    ROTATION_CONFLICT: "The password was changed meanwhile.",
    WRONG_PASSWORD: "Wrong password.",
    SHARE_WAIT: "Wait before the next attempt.",
    SHARE_LOCKED: "Too many attempts. Try again later.",
    SHARE_PAUSED: "This vault's password is being changed. Ask the sender for the new one.",
    VIEWER_REQUIRED: "Open the link again.",
    FILE_LAYOUT: "This file could not be prepared for upload.",
    CHUNK_SIZE: "A part of the file was damaged on the way. Try again.",
    UPLOAD_INCOMPLETE: "Some parts of the file have not arrived yet.",
    UPLOAD_FINISHED: "This file is uploaded already.",
    FILE_NOT_READY: "This file is still uploading.",
  } as Record<string, string>,

  /** Messages for limit errors; the API sends the limit in `data.limit` (plan section 9.1). */
  limitErrors: {
    TEXT_TOO_LARGE: (limit: number) => `A text block can hold at most ${formatBytes(limit)}.`,
    FILE_TOO_LARGE: (limit: number) => `A file can be at most ${formatBytes(limit)}.`,
    TOO_MANY_ITEMS: (limit: number) => `A vault can hold at most ${limit} items.`,
    VAULT_TOO_LARGE: (limit: number) => `A vault can hold at most ${formatBytes(limit)} in total.`,
    LIFETIME_TOO_LONG: (limit: number) =>
      `A vault can last at most ${limit} hours after its creation.`,
  } as Record<string, (limit: number) => string>,
} as const;

/** Byte counts as the limits are set: whole GiB or MiB when exact. */
export function formatBytes(n: number): string {
  const MiB = 1024 ** 2;
  const GiB = 1024 ** 3;
  if (n >= GiB && n % GiB === 0) return `${n / GiB} GiB`;
  if (n >= MiB && n % MiB === 0) return `${n / MiB} MiB`;
  return `${n} bytes`;
}

/** A file size for people: B, KB, MB or GB (binary units, one decimal). */
export function formatSize(n: number): string {
  const units = ["B", "KB", "MB", "GB"];
  let value = n;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${n} B` : `${value.toFixed(value < 10 ? 1 : 0)} ${units[unit]}`;
}

/** The message for an error code, falling back to the generic one. */
export function errorMessage(code: string, data?: unknown): string {
  const limit = (data as { limit?: unknown } | null | undefined)?.limit;
  const format = strings.limitErrors[code];
  if (format && typeof limit === "number") return format(limit);
  return strings.errors[code] ?? strings.errors.INTERNAL_SERVER_ERROR;
}
