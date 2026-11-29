package controllers

// ReadyResponse is the data of GET /api/v1/ready when the instance can serve requests.
type ReadyResponse struct {
	// Ready is always true in a success response; a not-ready instance answers 503.
	Ready bool `json:"ready"`
}
