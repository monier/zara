package controllers

// HealthResponse is the data of GET /api/v1/health.
type HealthResponse struct {
	// App is the service name, always "zara-api".
	App string `json:"app"`
	// Version is the running build's semantic version (apps/api/VERSION).
	Version string `json:"version"`
	// State is "Healthy" when every dependency answers, otherwise "Degraded".
	State string `json:"state"`
	// Dependencies lists each dependency and whether it answered.
	Dependencies []HealthDependency `json:"dependencies"`
}

// HealthDependency is one dependency's availability in HealthResponse.
type HealthDependency struct {
	// Name is the dependency's stable name, e.g. "postgres".
	Name string `json:"name"`
	// Available is true when the dependency answered the probe.
	Available bool `json:"available"`
}
