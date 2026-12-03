package services

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"
)

// What the vault retention job considers stale (plan section 9.2). They are constants, not
// settings: plan section 9.1 lists the UI-managed settings and 9.2 fixes "24 h" for uploads.
const (
	// StaleUploadAge removes a file upload that started, and last received a chunk, longer ago than
	// this (plan 9.2: "uploads left unfinished for 24 h"). An upload still making progress is kept.
	StaleUploadAge = 24 * time.Hour
	// StagingFileAge removes a chunk staging file an instance left behind when it stopped mid-copy.
	StagingFileAge = 24 * time.Hour
	// ViewerAttemptRetention keeps failed attempts for twice the rolling window that reads them.
	ViewerAttemptRetention = 2 * ViewerFailureWindow
	// ViewerStreamRetention removes "viewing now" rows a crashed instance never closed (live rows
	// are refreshed every 20 s and counted for 50 s).
	ViewerStreamRetention = 10 * time.Minute
	// IdleViewerAge removes viewer identifiers with no attempt and no session left after this long.
	IdleViewerAge = 2 * ViewerFailureWindow
	// RetentionBatchSize is how many rows one transaction of the jobs handles.
	RetentionBatchSize = 200
)

// RateEventRetention keeps rate events for twice the longest window of any rate rule.
var RateEventRetention = 2 * longestRateWindow()

// Keys of JobResult.Removed: what a retention run removed, by kind.
const (
	RemovedVaults         = "vaults"
	RemovedUploads        = "uploads"
	RemovedOrphanFolders  = "orphanVaultChunks"
	RemovedOrphanItems    = "orphanItemChunks"
	RemovedStagingFiles   = "stagingChunks"
	RemovedSessions       = "sessions"
	RemovedViewerSessions = "viewerSessions"
	RemovedViewerAttempts = "viewerAttempts"
	RemovedViewerStreams  = "viewerStreams"
	RemovedViewers        = "viewers"
	RemovedRateEvents     = "rateEvents"
	RemovedOIDCStates     = "oidcStates"
	RemovedAccounts       = "accounts"
	RemovedRegistrations  = "registrations"
)

// SkippedPaused marks a scheduled run that found its job paused and did nothing.
const SkippedPaused = "paused"

// JobResult is what a retention run records on its River row (metadata "output"): its descriptive
// name, the retention period it applied, and the counts removed. It is updated after every
// committed step and carried into the next attempt, so a run cut by a restart and retried reports
// the total of all its attempts.
type JobResult struct {
	Name          string `json:"name"`
	RetentionDays int64  `json:"retentionDays,omitempty"`
	Skipped       string `json:"skipped,omitempty"`
	// Outcome is what a vault expiry run found: ExpiryDeleted, ExpiryGone or ExpiryNotDue.
	Outcome string           `json:"outcome,omitempty"`
	Removed map[string]int64 `json:"removed"`
}

// JobResultFromMetadata reads the result recorded on a River row's metadata (zero when none).
func JobResultFromMetadata(metadata []byte) JobResult {
	var holder struct {
		Output *JobResult `json:"output"`
	}
	out := JobResult{Removed: map[string]int64{}}
	if len(metadata) == 0 || json.Unmarshal(metadata, &holder) != nil || holder.Output == nil {
		return out
	}
	out = *holder.Output
	if out.Removed == nil {
		out.Removed = map[string]int64{}
	}
	return out
}

func (r JobResult) clone() JobResult {
	out := r
	out.Removed = maps.Clone(r.Removed)
	if out.Removed == nil {
		out.Removed = map[string]int64{}
	}
	return out
}

// RunName is the descriptive name of a retention run (plan section 9.2).
func RunName(job string, retentionDays int64) string {
	switch job {
	case JobVaultRetention:
		return "Vault retention — delete expired vaults"
	case JobAccountRetention:
		return fmt.Sprintf("Account retention — delete accounts inactive for %d days", retentionDays)
	}
	return job
}

// RetentionRun is one attempt of a retention job.
type RetentionRun struct {
	// Job is JobVaultRetention or JobAccountRetention.
	Job string
	// Trigger is TriggerSchedule or TriggerManual: a scheduled run of a paused job does nothing.
	Trigger string
	// Previous is what earlier attempts of the same run removed (from the River row).
	Previous JobResult
	// Flush records the result so far; it is called after every committed step.
	Flush func(JobResult)
}

// RetentionService performs the retention jobs' work (plan section 9.2). It is called by the job
// workers only; every step is its own transaction and is safe to repeat, so a run interrupted at
// any point and retried — on any instance — finishes the work without removing anything twice.
type RetentionService interface {
	// Run performs one attempt and returns the run's cumulative result. The vault job removes
	// expired vaults (rows, chunks, vault.gone), stale uploads, chunk folders without a vault,
	// stale staging files and expired short-lived rows. The account job removes accounts not
	// signed in for accounts.retentionDays (with their vaults) and registrations pending as long —
	// never an account whose role grants Global-ReadWrite.
	Run(ctx context.Context, in RetentionRun) (JobResult, error)
}

func longestRateWindow() time.Duration {
	var longest time.Duration
	for _, rule := range []RateRule{RegisterRule, SignInFailureRule, PreloginRule, ViewerIssueRule, ShareHelloRule, ShareUnlockRule, ShareMissRule} {
		longest = max(longest, rule.Window)
	}
	return longest
}
