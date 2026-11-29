package database

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Probe checks that PostgreSQL answers.
type Probe struct {
	pool *pgxpool.Pool
}

// NewProbe returns a probe over pool.
func NewProbe(pool *pgxpool.Pool) *Probe { return &Probe{pool: pool} }

// Name implements services.DependencyProbe.
func (p *Probe) Name() string { return "postgres" }

// Check implements services.DependencyProbe.
func (p *Probe) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.pool.Ping(ctx)
}
