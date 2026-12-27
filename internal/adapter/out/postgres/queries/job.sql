-- name: ClaimJob :execrows
INSERT INTO platform.plugin_jobs (plugin_id, job, next_run_at)
VALUES (@plugin_id, @job, now() + @every::interval)
ON CONFLICT (plugin_id, job) DO UPDATE SET next_run_at = EXCLUDED.next_run_at
WHERE platform.plugin_jobs.next_run_at <= now();
