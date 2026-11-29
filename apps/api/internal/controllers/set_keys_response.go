package controllers

// SetKeysResponse is the data of PUT /api/v1/auth/keys. The account's other sessions are ended.
type SetKeysResponse struct {
	// Account is the updated account; mustChangePassword is now false.
	Account AccountPayload `json:"account"`
}
