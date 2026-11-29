-- Job schedules (plan section 9.2): the pause switch of each retention job. Runs and history are
-- River's own rows (river_job), read through the River client.

-- name: ListJobSchedules :many
SELECT * FROM job_schedules ORDER BY job_key;

-- name: GetJobSchedule :one
SELECT * FROM job_schedules WHERE job_key = @job_key;

-- name: SetJobPaused :one
UPDATE job_schedules
SET paused_at = CASE WHEN @paused::boolean THEN COALESCE(paused_at, now()) ELSE NULL END,
    paused_by = CASE WHEN @paused::boolean THEN COALESCE(paused_by, @actor::text) ELSE NULL END,
    updated_at = now(), updated_by = @actor::text
WHERE job_key = @job_key
RETURNING *;
