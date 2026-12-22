-- name: InsertAuditRecord :exec
INSERT INTO audit_records (id, actor_id, action, subject_id, details, client_ip, user_agent, created_at)
VALUES (@id, sqlc.narg(actor_id), @action, @subject_id, @details, sqlc.narg(client_ip), sqlc.narg(user_agent), @created_at);

-- name: AuditRecordsOf :many
SELECT * FROM audit_records WHERE subject_id = @subject_id ORDER BY created_at, id;
