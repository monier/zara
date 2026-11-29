package services

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

type stubProbe struct {
	name string
	err  error
}

func (p stubProbe) Name() string                { return p.name }
func (p stubProbe) Check(context.Context) error { return p.err }

type gate bool

func (g gate) Ready() bool { return bool(g) }

var quiet = slog.New(slog.NewJSONHandler(io.Discard, nil))

func TestCheck_IsReadyWhenEveryDependencyAnswersAndMigrationsAreDone(t *testing.T) {
	out := NewHealthService([]DependencyProbe{stubProbe{name: "postgres"}}, gate(true), quiet).Check(context.Background())

	assert.True(t, out.Healthy)
	assert.True(t, out.Ready)
	assert.Equal(t, []DependencyStatus{{Name: "postgres", Available: true}}, out.Dependencies)
}

func TestCheck_IsHealthyButNotReadyWhileMigrationsRun(t *testing.T) {
	out := NewHealthService([]DependencyProbe{stubProbe{name: "postgres"}}, gate(false), quiet).Check(context.Background())

	assert.True(t, out.Healthy)
	assert.False(t, out.Ready)
}

func TestCheck_ReportsAnUnavailableDependency(t *testing.T) {
	out := NewHealthService([]DependencyProbe{stubProbe{name: "postgres", err: errors.New("refused")}}, gate(true), quiet).Check(context.Background())

	assert.False(t, out.Healthy)
	assert.False(t, out.Ready)
	assert.Equal(t, []DependencyStatus{{Name: "postgres", Available: false}}, out.Dependencies)
}
