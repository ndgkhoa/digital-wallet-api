package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit/store"
)

type repository struct {
	q *store.Queries
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

func (r *repository) insert(ctx context.Context, id uuid.UUID, rec Record) error {
	details := rec.Details
	if details == nil {
		details = map[string]string{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("encode audit details: %w", err)
	}
	var actor *uuid.UUID
	if rec.ActorID != uuid.Nil {
		actor = &rec.ActorID
	}
	params := store.InsertAuditRecordParams{
		ID: id, ActorID: actor, Action: string(rec.Action), SubjectID: rec.SubjectID, Details: raw, CreatedAt: rec.At,
	}
	if ip := rec.Origin.ClientIP; ip.IsValid() {
		params.ClientIp = &ip
	}
	if ua := rec.Origin.UserAgent; ua != "" {
		params.UserAgent = &ua
	}
	err = r.q.InsertAuditRecord(ctx, params)
	if err != nil {
		return fmt.Errorf("write audit record: %w", err)
	}
	return nil
}

func (r *repository) of(ctx context.Context, subjectID uuid.UUID) ([]Record, error) {
	rows, err := r.q.AuditRecordsOf(ctx, subjectID)
	if err != nil {
		return nil, fmt.Errorf("read audit records: %w", err)
	}
	out := make([]Record, 0, len(rows))
	for _, row := range rows {
		rec := Record{Action: Action(row.Action), SubjectID: row.SubjectID, At: row.CreatedAt.UTC()}
		if row.ActorID != nil {
			rec.ActorID = *row.ActorID
		}
		if row.ClientIp != nil {
			rec.Origin.ClientIP = *row.ClientIp
		}
		if row.UserAgent != nil {
			rec.Origin.UserAgent = *row.UserAgent
		}
		if err := json.Unmarshal(row.Details, &rec.Details); err != nil {
			return nil, fmt.Errorf("decode audit details: %w", err)
		}
		out = append(out, rec)
	}
	return out, nil
}
