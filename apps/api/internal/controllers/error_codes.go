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
