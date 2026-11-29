package services

// KdfParams are the browser's Argon2id cost parameters for an account (plan section 3). The server
// stores and serves them; it never runs this derivation.
type KdfParams struct {
	Algorithm   string `json:"algorithm"`
	MemoryKiB   int    `json:"memoryKiB"`
	Iterations  int    `json:"iterations"`
	Parallelism int    `json:"parallelism"`
}

// DefaultKdfParams are served by /config and by the fake prelogin answer, and must equal the web
// app's DEFAULT_KDF_PARAMS (apps/web/src/services/crypto/argon2.ts): 64 MiB, 3 passes, one lane.
var DefaultKdfParams = KdfParams{Algorithm: "argon2id", MemoryKiB: 65536, Iterations: 3, Parallelism: 1}
