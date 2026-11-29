package controllers

// LoginResponse is the data of POST /api/v1/auth/login; the session cookie is set too. A pending
// account signs in only as far as its status: the browser shows "Waiting for approval".
type LoginResponse struct {
	// Account is the signed-in account with its wrapped account key.
	Account AccountPayload `json:"account"`
}
