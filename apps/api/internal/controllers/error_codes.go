package controllers

// Domain error codes beyond the standard set (runner api-conventions → Error codes). The web app
// maps each one to its own message in apps/web/src/strings.ts.
const (
	// CodeInvalidCredentials: wrong password, unknown email or disabled account — one answer.
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	// CodeCurrentPasswordIncorrect: a password change whose current password is wrong.
	CodeCurrentPasswordIncorrect = "CURRENT_PASSWORD_INCORRECT"
)

// Administration error codes (plan section 5, administration guards).
const (
	// CodeLastAdministrator: the change would leave no active Global-ReadWrite account.
	CodeLastAdministrator = "LAST_ADMINISTRATOR"
	// CodeOwnAccount: an administrator may not delete, disable or reset their own account here.
	CodeOwnAccount = "OWN_ACCOUNT"
	// CodeNotPending: an approval of an account that is not waiting for one.
	CodeNotPending = "NOT_PENDING"
	// CodeAccountPending: a change to a registration that must be approved or rejected first.
	CodeAccountPending = "ACCOUNT_PENDING"
	// CodeNotPasswordAccount: a password reset of an account that does not sign in with a password.
	CodeNotPasswordAccount = "NOT_PASSWORD_ACCOUNT"
	// CodeEmailTaken: another account already has this email.
	CodeEmailTaken = "EMAIL_TAKEN"
)

// CodePasswordChangeRequired: the account must replace its temporary password before any route
// other than /auth/me, /auth/keys and /auth/logout.
const CodePasswordChangeRequired = "PASSWORD_CHANGE_REQUIRED"

// Vault error codes (plan sections 5 and 9.1). Limit errors carry `data: {limit}` so the message
// can name the value.
const (
	// CodeTagTaken: another vault has this tag; the browser draws another vault ID.
	CodeTagTaken = "TAG_TAKEN"
	// CodeItemExists: an item with this id exists already.
	CodeItemExists = "ITEM_EXISTS"
	// CodeRevisionConflict: the item changed since the revision the browser edited.
	CodeRevisionConflict = "REVISION_CONFLICT"
	// CodeItemOrderMismatch: a reorder that does not list exactly the vault's items.
	CodeItemOrderMismatch = "ITEM_ORDER_MISMATCH"
	// CodeExpiryInPast: the expiry is not in the future.
	CodeExpiryInPast = "EXPIRY_IN_PAST"
	// CodeLifetimeTooLong: the expiry is after the vault's ceiling (limit in hours).
	CodeLifetimeTooLong = "LIFETIME_TOO_LONG"
	// CodeTextTooLarge: a text item over limits.textItemBytes (limit in bytes).
	CodeTextTooLarge = "TEXT_TOO_LARGE"
	// CodeTooManyItems: a vault already at limits.itemsPerVault (limit = count).
	CodeTooManyItems = "TOO_MANY_ITEMS"
	// CodeVaultTooLarge: a vault over limits.vaultBytes (limit in bytes).
	CodeVaultTooLarge = "VAULT_TOO_LARGE"
)

// Sharing error codes (plan sections 5 and 6.2). Attempt answers carry `data` with the viewer's
// state: attemptsLeft, retryAt / retryInSeconds, lockedUntil / lockedForSeconds.
const (
	// CodeRotationConflict: the password generation changed since the browser read it.
	CodeRotationConflict = "ROTATION_CONFLICT"
	// CodeWrongPassword: a counted failure — wrong password, wrong epoch or malformed verifier.
	CodeWrongPassword = "WRONG_PASSWORD"
	// CodeShareWait: refused, not counted: the 30-second wait after a failure runs.
	CodeShareWait = "SHARE_WAIT"
	// CodeShareLocked: refused, not counted: three failures in 24 hours.
	CodeShareLocked = "SHARE_LOCKED"
	// CodeSharePaused: refused, not counted: the vault waits for its automatic rotation.
	CodeSharePaused = "SHARE_PAUSED"
	// CodeViewerRequired: unlock without a viewer identifier (call hello first).
	CodeViewerRequired = "VIEWER_REQUIRED"
)

// File error codes (plan sections 3.4 and 9.1).
const (
	// CodeFileTooLarge: a file over limits.fileBytes (limit in bytes), refused before any chunk.
	CodeFileTooLarge = "FILE_TOO_LARGE"
	// CodeFileLayout: the declared chunk count does not match the declared size.
	CodeFileLayout = "FILE_LAYOUT"
	// CodeChunkSize: a chunk whose length is not the one its index requires.
	CodeChunkSize = "CHUNK_SIZE"
	// CodeUploadIncomplete: complete while chunks are missing.
	CodeUploadIncomplete = "UPLOAD_INCOMPLETE"
	// CodeUploadFinished: a chunk for a file that is complete already.
	CodeUploadFinished = "UPLOAD_FINISHED"
	// CodeFileNotReady: a chunk download of a file still uploading.
	CodeFileNotReady = "FILE_NOT_READY"
	// CodeStorageUnavailable: the chunk storage service did not answer; retry shortly (503 with
	// Retry-After).
	CodeStorageUnavailable = "STORAGE_UNAVAILABLE"
)

// Single sign-on error codes (plan sections 5 and 6.1).
const (
	// CodeProviderInUse: removing a provider, or changing its issuer, while accounts sign in with it.
	CodeProviderInUse = "PROVIDER_IN_USE"
	// CodeKeysAlreadySet: a first encryption passphrase for an account that already has one.
	CodeKeysAlreadySet = "KEYS_ALREADY_SET"
)
