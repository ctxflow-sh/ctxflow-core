-- name: ClaimTurn :one
-- Takes the turn of the next request: it creates the row, or moves next_check_at when it is due, in one statement, so
-- any number of replicas make one request per turn. No row is returned when it is not due.
INSERT INTO version_check AS v (ping_id, next_check_at)
VALUES (@ping_id, now() + interval '24 hours' + random() * interval '60 minutes')
ON CONFLICT (singleton) DO UPDATE SET next_check_at = EXCLUDED.next_check_at
WHERE v.next_check_at <= now()
RETURNING ping_id;

-- name: StoreAnswer :exec
-- Keeps the last valid answer and the version it was asked about.
UPDATE version_check
SET answer = @answer, checked_version = @version, checked_at = now()
WHERE ping_id = @ping_id;

-- name: DelayNextCheck :exec
-- Moves the next turn later, never earlier.
UPDATE version_check
SET next_check_at = greatest(next_check_at, now() + make_interval(secs => @seconds))
WHERE ping_id = @ping_id;

-- name: GetState :one
SELECT checked_at, checked_version, answer FROM version_check;
