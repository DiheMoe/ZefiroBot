-- name: CommitAuthor :one
SELECT name, email FROM platform.commit_author;

-- name: SetCommitAuthor :exec
INSERT INTO platform.commit_author (name, email)
VALUES (@name, @email)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name,
    email = EXCLUDED.email;
