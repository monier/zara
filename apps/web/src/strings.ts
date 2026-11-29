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
    signOut: "Sign out",
  },

  vaults: {
    title: "Vaults",
    empty: "No vaults yet.",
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
  } as Record<string, string>,
} as const;

/** The message for an error code, falling back to the generic one. */
export function errorMessage(code: string): string {
  return strings.errors[code] ?? strings.errors.INTERNAL_SERVER_ERROR;
}
