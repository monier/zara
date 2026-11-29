package controllers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// fakeJobs is a JobService that knows the two retention jobs and one run (#7).
type fakeJobs struct {
	enabled map[string]bool
	runs    int
}

func (f *fakeJobs) known(job string) bool {
	return job == services.JobVaultRetention || job == services.JobAccountRetention
}

func (f *fakeJobs) Definitions(context.Context) ([]services.JobDefinition, error) {
	return []services.JobDefinition{{Key: services.JobVaultRetention, Schedule: services.ScheduleEveryMinute, Enabled: true}}, nil
}

func (f *fakeJobs) SetEnabled(_ context.Context, _ pgtype.UUID, job string, enabled bool) (services.JobDefinition, error) {
	if !f.known(job) {
		return services.JobDefinition{}, services.ErrNotFound
	}
	if f.enabled == nil {
		f.enabled = map[string]bool{}
	}
	f.enabled[job] = enabled
	return services.JobDefinition{Key: job, Enabled: enabled}, nil
}

func (f *fakeJobs) RunNow(_ context.Context, _ pgtype.UUID, job, _ string) (services.RunNowOutputs, error) {
	if !f.known(job) {
		return services.RunNowOutputs{}, services.ErrNotFound
	}
	f.runs++
	return services.RunNowOutputs{Run: services.JobRun{ID: 7, Job: job, Status: "queued", CreatedAt: time.Now()}, AlreadyRunning: f.runs > 1}, nil
}

func (f *fakeJobs) Runs(_ context.Context, job string, _, _ int) ([]services.JobRun, int, error) {
	if job != "" && !f.known(job) {
		return nil, 0, services.ErrNotFound
	}
	return []services.JobRun{{ID: 7, Job: services.JobVaultRetention, Name: services.RunName(services.JobVaultRetention, 0), Status: "succeeded", Removed: map[string]int64{"vaults": 2}}}, 1, nil
}

func (f *fakeJobs) Run(_ context.Context, id int64) (services.JobRun, error) {
	if id != 7 {
		return services.JobRun{}, services.ErrNotFound
	}
	return services.JobRun{ID: 7, Job: services.JobVaultRetention, Status: "succeeded"}, nil
}

func jobsRouter(jobs *fakeJobs) http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auth := NewAuthMiddleware(adminSessions(), logger)
	c := NewAdminJobsController(jobs, validation.New(), logger)
	r := chi.NewRouter()
	r.Use(auth.Authenticate)
	r.Route("/api/v1/admin", func(admin chi.Router) {
		admin.Use(auth.RequirePermission(services.PermissionGlobalReadWrite))
		admin.Get("/jobs", c.List)
		admin.Put("/jobs/{key}", c.SetEnabled)
		admin.Post("/jobs/{key}/run", c.RunNow)
		admin.Get("/job-runs", c.Runs)
		admin.Get("/job-runs/{id}", c.Run)
	})
	return r
}

func TestAdminJobs_RunNowAnswers202AndNamesAnAlreadyRunningRun(t *testing.T) {
	jobs := &fakeJobs{}
	h := jobsRouter(jobs)
	rec, body := send(h, http.MethodPost, "/api/v1/admin/jobs/vault-retention/run", "", asAdmin())
	require.Equal(t, http.StatusAccepted, rec.Code)
	data := body["data"].(map[string]any)
	assert.Equal(t, false, data["alreadyRunning"])
	assert.Equal(t, float64(7), data["run"].(map[string]any)["id"])
	_, body = send(h, http.MethodPost, "/api/v1/admin/jobs/vault-retention/run", "", asAdmin())
	assert.Equal(t, true, body["data"].(map[string]any)["alreadyRunning"])
}

func TestAdminJobs_UnknownJobsAndRunsAre404AndBodiesAreValidated(t *testing.T) {
	jobs := &fakeJobs{}
	h := jobsRouter(jobs)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/admin/jobs/other/run", ""},
		{http.MethodPut, "/api/v1/admin/jobs/other", `{"enabled":true}`},
		{http.MethodGet, "/api/v1/admin/job-runs/8", ""},
		{http.MethodGet, "/api/v1/admin/job-runs/abc", ""},
	} {
		rec, _ := send(h, c.method, c.path, c.body, asAdmin())
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s %s", c.method, c.path)
	}
	rec, _ := send(h, http.MethodPut, "/api/v1/admin/jobs/vault-retention", `{}`, asAdmin())
	assert.Equal(t, http.StatusBadRequest, rec.Code, "enabled is required")
	rec, _ = send(h, http.MethodGet, "/api/v1/admin/job-runs?job=other", "", asAdmin())
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec, body := send(h, http.MethodPut, "/api/v1/admin/jobs/account-retention", `{"enabled":false}`, asAdmin())
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, false, jobs.enabled[services.JobAccountRetention])
	assert.Equal(t, false, body["data"].(map[string]any)["job"].(map[string]any)["enabled"])
}

func TestAdminJobs_RunsArePaged(t *testing.T) {
	rec, body := send(jobsRouter(&fakeJobs{}), http.MethodGet, "/api/v1/admin/job-runs?take=10", "", asAdmin())
	require.Equal(t, http.StatusOK, rec.Code)
	data := body["data"].(map[string]any)
	assert.Equal(t, float64(1), data["page"].(map[string]any)["total"])
	item := data["items"].([]any)[0].(map[string]any)
	assert.Equal(t, "Vault retention — delete expired vaults", item["name"])
	assert.Equal(t, float64(2), item["removed"].(map[string]any)["vaults"])
}
