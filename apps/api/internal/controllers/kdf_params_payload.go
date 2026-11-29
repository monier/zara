package controllers

import "zara/api/internal/services"

// KdfParamsPayload is the shared value type for Argon2id parameters, nested in several payloads.
// Bounds mirror the browser's assertKdfParams (apps/web/src/services/crypto/argon2.ts): never
// weaker than the plan's defaults, never absurdly expensive.
type KdfParamsPayload struct {
	// Algorithm is always "argon2id".
	Algorithm string `json:"algorithm" validate:"required,eq=argon2id"`
	// MemoryKiB is the memory cost in KiB: 65536 (64 MiB) to 1048576 (1 GiB).
	MemoryKiB int `json:"memoryKiB" validate:"min=65536,max=1048576"`
	// Iterations is the number of passes: 3 to 10.
	Iterations int `json:"iterations" validate:"min=3,max=10"`
	// Parallelism is the number of lanes: 1 to 4.
	Parallelism int `json:"parallelism" validate:"min=1,max=4"`
}

func toKdfParamsPayload(p services.KdfParams) KdfParamsPayload {
	return KdfParamsPayload{Algorithm: p.Algorithm, MemoryKiB: p.MemoryKiB, Iterations: p.Iterations, Parallelism: p.Parallelism}
}

func (p KdfParamsPayload) toService() services.KdfParams {
	return services.KdfParams{Algorithm: p.Algorithm, MemoryKiB: p.MemoryKiB, Iterations: p.Iterations, Parallelism: p.Parallelism}
}
