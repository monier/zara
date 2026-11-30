package controllers

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// AdminJobsController serves the job administration of plan section 5 (Global-ReadWrite, enforced
// at the route; deviation D-5: no per-job permission codes). Plan section 5's PATCH
// /admin/jobs/{key} is PUT with the one mutable field, `enabled`.
type AdminJobsController struct {
	jobs      services.JobService
	validator *validation.Validator
	logger    *slog.Logger
}

// NewAdminJobsController returns the controller.
func NewAdminJobsController(jobs services.JobService, validator *validation.Validator, logger *slog.Logger) *AdminJobsController {
	return &AdminJobsController{jobs: jobs, validator: validator, logger: logger}
}

// JobRunPayload is one run.
type JobRunPayload struct {
	ID            int64            `json:"id"`
	Job           string           `json:"job"`
	Name          string           `json:"name"`
	Trigger       string           `json:"trigger"`
	RequestedBy   *string          `json:"requestedBy"`
	Status        string           `json:"status"`
	Attempt       int              `json:"attempt"`
	CreatedAt     string           `json:"createdAt"`
	ScheduledAt   string           `json:"scheduledAt"`
	StartedAt     *string          `json:"startedAt"`
	FinishedAt    *string          `json:"finishedAt"`
	RetentionDays *int64           `json:"retentionDays"`
	Removed       map[string]int64 `json:"removed"`
	Error         *string          `json:"error"`
}

// JobDefinitionPayload is one job.
type JobDefinitionPayload struct {
	Key           string         `json:"key"`
	Schedule      string         `json:"schedule"`
	Enabled       bool           `json:"enabled"`
	PausedAt      *string        `json:"pausedAt"`
	NextRunAt     *string        `json:"nextRunAt"`
	LastRun       *JobRunPayload `json:"lastRun"`
	ActiveRun     *JobRunPayload `json:"activeRun"`
	RetentionDays *int64         `json:"retentionDays"`
}

// SetJobEnabledRequest pauses or resumes a job's schedule.
type SetJobEnabledRequest struct {
	Enabled *bool `json:"enabled" validate:"required"`
}

// RunNowResponse is the run "Run now" queued, or the one already waiting or running.
type RunNowResponse struct {
	Run            JobRunPayload `json:"run"`
	AlreadyRunning bool          `json:"alreadyRunning"`
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func optionalDays(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

func toJobRunPayload(r services.JobRun) JobRunPayload {
	removed := r.Removed
	if removed == nil {
		removed = map[string]int64{}
	}
	return JobRunPayload{
		ID: r.ID, Job: r.Job, Name: r.Name, Trigger: r.Trigger, RequestedBy: optionalString(r.RequestedBy),
		Status: r.Status, Attempt: r.Attempt, CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339Nano),
		ScheduledAt: r.ScheduledAt.UTC().Format(time.RFC3339Nano),
		StartedAt:   formatPreciseTime(r.StartedAt), FinishedAt: formatPreciseTime(r.FinishedAt),
		RetentionDays: optionalDays(r.RetentionDays), Removed: removed, Error: optionalString(r.Error),
	}
}

func formatPreciseTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}

func toJobDefinitionPayload(d services.JobDefinition) JobDefinitionPayload {
	out := JobDefinitionPayload{
		Key: d.Key, Schedule: d.Schedule, Enabled: d.Enabled, PausedAt: formatPreciseTime(d.PausedAt),
		NextRunAt: formatPreciseTime(d.NextRunAt), RetentionDays: optionalDays(d.RetentionDays),
	}
	if d.LastRun != nil {
		run := toJobRunPayload(*d.LastRun)
		out.LastRun = &run
	}
	if d.ActiveRun != nil {
		run := toJobRunPayload(*d.ActiveRun)
		out.ActiveRun = &run
	}
	return out
}

// List answers GET /api/v1/admin/jobs.
func (c *AdminJobsController) List(w http.ResponseWriter, r *http.Request) {
	defs, err := c.jobs.Definitions(r.Context())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	items := make([]JobDefinitionPayload, 0, len(defs))
	for _, d := range defs {
		items = append(items, toJobDefinitionPayload(d))
	}
	httpx.Success(w, http.StatusOK, map[string]any{"jobs": items})
}

// SetEnabled answers PUT /api/v1/admin/jobs/{key}: pause (enabled false) or resume the schedule.
func (c *AdminJobsController) SetEnabled(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req SetJobEnabledRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if !validateBody(w, c.validator, &req) {
		return
	}
	key := chi.URLParam(r, "key")
	def, err := c.jobs.SetEnabled(r.Context(), principal.UserID, key, *req.Enabled)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	c.logger.InfoContext(r.Context(), "job schedule changed", slog.String("job", key), slog.Bool("enabled", *req.Enabled), slog.String("actor", principal.UserID.String()))
	httpx.Success(w, http.StatusOK, map[string]any{"job": toJobDefinitionPayload(def)})
}

// RunNow answers POST /api/v1/admin/jobs/{key}/run with 202: the run queued, or the one already
// waiting or running (alreadyRunning) — never a second one.
func (c *AdminJobsController) RunNow(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	key := chi.URLParam(r, "key")
	out, err := c.jobs.RunNow(r.Context(), principal.UserID, key, httpx.CorrelationID(r.Context()))
	if err != nil {
		c.fail(w, r, err)
		return
	}
	c.logger.InfoContext(r.Context(), "job run requested", slog.String("job", key), slog.Int64("jobId", out.Run.ID),
		slog.Bool("alreadyRunning", out.AlreadyRunning), slog.String("actor", principal.UserID.String()))
	httpx.Success(w, http.StatusAccepted, RunNowResponse{Run: toJobRunPayload(out.Run), AlreadyRunning: out.AlreadyRunning})
}

// Runs answers GET /api/v1/admin/job-runs?job=&skip=&take= — newest first.
func (c *AdminJobsController) Runs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	skip, okSkip := intParam(query.Get("skip"), 0)
	take, okTake := intParam(query.Get("take"), defaultPageSize)
	if !okSkip || !okTake || skip < 0 || take < 1 {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "skip and take must be non-negative whole numbers.")
		return
	}
	take = min(take, maxPageSize)
	runs, total, err := c.jobs.Runs(r.Context(), query.Get("job"), skip, take)
	if errors.Is(err, services.ErrNotFound) {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "job must be vault-retention, account-retention or vault-expiry.")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	items := make([]JobRunPayload, 0, len(runs))
	for _, run := range runs {
		items = append(items, toJobRunPayload(run))
	}
	httpx.SuccessPaged(w, items, httpx.Page{Skip: skip, Take: take, Total: total})
}

// Run answers GET /api/v1/admin/job-runs/{id}.
func (c *AdminJobsController) Run(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such run.")
		return
	}
	run, err := c.jobs.Run(r.Context(), id)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, map[string]any{"run": toJobRunPayload(run)})
}

func (c *AdminJobsController) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, services.ErrNotFound) {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such job or run.")
		return
	}
	c.logger.ErrorContext(r.Context(), "job request failed", slog.String("error", err.Error()))
	httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
}
