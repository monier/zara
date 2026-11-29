package controllers

// RegisterResponse is the data of POST /api/v1/auth/register. The session cookie is set too; a
// pending account's session grants nothing until it is approved.
type RegisterResponse struct {
	// Account is the new account: status "active" (first account, or automatic approval) or "pending".
	Account AccountPayload `json:"account"`
}
