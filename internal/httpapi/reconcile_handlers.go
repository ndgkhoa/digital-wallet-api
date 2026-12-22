package httpapi

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
)

func (s *Server) ListSettlementBreaks(ctx context.Context, request gen.ListSettlementBreaksRequestObject) (gen.ListSettlementBreaksResponseObject, error) {
	after, err := decodeCursor(request.Params.Cursor)
	if err != nil {
		return nil, err
	}
	limit := pageSize(request.Params.Limit)
	filter := reconcile.Filter{Limit: limit + 1}
	if after != nil {
		filter.After = *after
	}
	if p := request.Params; p.Status != nil {
		filter.Status = reconcile.Status(*p.Status)
	}
	if p := request.Params; p.Type != nil {
		filter.Type = reconcile.BreakType(*p.Type)
	}
	if p := request.Params; p.BusinessDate != nil {
		filter.Date = p.BusinessDate.Time
	}
	breaks, err := s.reconcile.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	page := gen.SettlementBreakPage{Items: make([]gen.SettlementBreak, 0, min(len(breaks), limit))}
	for i, b := range breaks {
		if i == limit {
			page.NextCursor = encodeCursor(breaks[i-1].ID())
			break
		}
		page.Items = append(page.Items, toSettlementBreak(b))
	}
	return gen.ListSettlementBreaks200JSONResponse{Body: page}, nil
}

func (s *Server) GetSettlementBreak(ctx context.Context, request gen.GetSettlementBreakRequestObject) (gen.GetSettlementBreakResponseObject, error) {
	b, err := s.reconcile.Get(ctx, request.BreakId)
	if err != nil {
		return nil, err
	}
	return gen.GetSettlementBreak200JSONResponse{Body: toSettlementBreak(b)}, nil
}

func (s *Server) AssignSettlementBreak(ctx context.Context, request gen.AssignSettlementBreakRequestObject) (gen.AssignSettlementBreakResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.reconcile.Assign(ctx, reconcile.AssignCommand{Actor: actor, BreakID: request.BreakId, AssigneeID: request.Body.AssigneeId})
	if err != nil {
		return nil, err
	}
	return gen.AssignSettlementBreak200JSONResponse{Body: toSettlementBreak(b)}, nil
}

func (s *Server) ResolveSettlementBreak(ctx context.Context, request gen.ResolveSettlementBreakRequestObject) (gen.ResolveSettlementBreakResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	cmd := reconcile.ResolveCommand{Actor: actor, BreakID: request.BreakId, Reason: request.Body.Reason}
	if a := request.Body.Adjustment; a != nil {
		currency, err := money.ParseCurrency(a.Currency)
		if err != nil {
			return nil, err
		}
		amount, err := money.Parse(a.Amount, currency)
		if err != nil {
			return nil, err
		}
		cmd.Adjustment = &reconcile.Adjustment{
			Amount: amount, Effect: reconcile.Effect(a.Effect), Counterpart: reconcile.Counterpart(a.Counterpart),
		}
	}
	b, err := s.reconcile.Resolve(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return gen.ResolveSettlementBreak200JSONResponse{Body: toSettlementBreak(b)}, nil
}

func (s *Server) ApproveSettlementBreak(ctx context.Context, request gen.ApproveSettlementBreakRequestObject) (gen.ApproveSettlementBreakResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	approval, err := s.reconcile.Approve(ctx, reconcile.ApproveCommand{
		Actor: actor, BreakID: request.BreakId, IdempotencyKey: request.Params.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	response := gen.ApproveSettlementBreak200JSONResponse{Body: toSettlementBreak(approval.Break)}
	if approval.Replayed {
		response.Headers.IdempotentReplayed = &approval.Replayed
	}
	return response, nil
}

func (s *Server) RejectSettlementBreak(ctx context.Context, request gen.RejectSettlementBreakRequestObject) (gen.RejectSettlementBreakResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.reconcile.Reject(ctx, reconcile.RejectCommand{Actor: actor, BreakID: request.BreakId, Reason: request.Body.Reason})
	if err != nil {
		return nil, err
	}
	return gen.RejectSettlementBreak200JSONResponse{Body: toSettlementBreak(b)}, nil
}

// toSettlementBreak leaves out every field the break does not have yet.
func toSettlementBreak(b reconcile.Break) gen.SettlementBreak {
	body := gen.SettlementBreak{
		Id: b.ID(), BusinessDate: openapi_types.Date{Time: b.BusinessDate()}, Type: gen.SettlementBreakType(b.Type()),
		Status: gen.SettlementBreakStatus(b.Status()), Currency: string(b.Currency()), CreatedAt: b.CreatedAt(), UpdatedAt: b.UpdatedAt(),
		LineId: optionalUUID(b.LineID()), RecordId: optionalUUID(b.RecordID()), AssigneeId: optionalUUID(b.AssigneeID()),
		ResolvedBy: optionalUUID(b.ResolvedBy()), ApprovedBy: optionalUUID(b.ApprovedBy()), EntryId: optionalUUID(b.EntryID()),
		BankAmount: optionalMinor(b.BankAmount()), LedgerAmount: optionalMinor(b.LedgerAmount()), ResolvedAt: optionalTime(b.ResolvedAt()),
	}
	if d := b.RecordDirection(); d != "" {
		recordType := gen.SettlementBreakRecordType(d)
		body.RecordType = &recordType
	}
	if r := b.Reason(); r != "" {
		body.Reason = &r
	}
	if a := b.Adjustment(); a != nil {
		body.Adjustment = &gen.SettlementAdjustment{
			Amount: minorUnits(a.Amount), Currency: string(a.Amount.Currency()),
			Effect: gen.SettlementAdjustmentEffect(a.Effect), Counterpart: gen.SettlementAdjustmentCounterpart(a.Counterpart),
		}
	}
	return body
}

func optionalUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func optionalMinor(minor int64) *string {
	if minor == 0 {
		return nil
	}
	s := strconv.FormatInt(minor, 10)
	return &s
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
