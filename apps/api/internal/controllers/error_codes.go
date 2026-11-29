package controllers

// Domain error codes beyond the standard set (runner api-conventions → Error codes). The web app
// maps each one to its own message in apps/web/src/strings.ts.
const (
	// CodeInvalidCredentials: wrong password, unknown email or disabled account — one answer.
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	// CodeCurrentPasswordIncorrect: a password change whose current password is wrong.
	CodeCurrentPasswordIncorrect = "CURRENT_PASSWORD_INCORRECT"
)
