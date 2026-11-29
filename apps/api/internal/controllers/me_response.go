package controllers

// MeResponse is the data of GET /api/v1/auth/me: the caller's account with freshly computed
// permissions, so the browser always gates on live server authority.
type MeResponse struct {
	// Account is the caller's account.
	Account AccountPayload `json:"account"`
}
