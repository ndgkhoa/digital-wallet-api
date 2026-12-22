-- name: InsertAuditRecord :exec
INSERT INTO audit_records (id, actor_id, action, subject_id, details, created_at)
VALUES (@id, sqlc.narg(actor_id), @action, @subject_id, @details, @created_at);

-- name: AuditRecordsOf :many
SELECT * FROM audit_records WHERE subject_id = @subject_id ORDER BY created_at, id;
