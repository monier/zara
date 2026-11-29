package controllers

// PreloginRequest is the body of POST /api/v1/auth/prelogin.
type PreloginRequest struct {
	// Email is the address the browser is about to sign in with (trimmed and lower-cased).
	Email string `json:"email" validate:"required,email,max=254"`
}
