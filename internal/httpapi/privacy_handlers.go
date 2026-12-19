package httpapi

import (
	"context"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

func (s *Server) ExportPersonalData(ctx context.Context, _ gen.ExportPersonalDataRequestObject) (gen.ExportPersonalDataResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	export, err := s.identity.Export(ctx, actor)
	if err != nil {
		return nil, err
	}
	sessions := make([]gen.ExportedSession, len(export.Sessions))
	for i, session := range export.Sessions {
		sessions[i] = gen.ExportedSession{Id: session.ID, CreatedAt: session.CreatedAt, ExpiresAt: session.ExpiresAt, RevokedAt: session.RevokedAt}
		if session.RevokeReason != "" {
			reason := gen.ExportedSessionRevokeReason(session.RevokeReason)
			sessions[i].RevokeReason = &reason
		}
	}
	return gen.ExportPersonalData200JSONResponse{Body: gen.PersonalDataExport{
		Profile: toProfile(export.Profile),
		Consent: gen.ExportedConsent{PrivacyPolicyVersion: export.PrivacyPolicyVersion, ConsentedAt: export.ConsentedAt},
		Wallet: gen.ExportedWallet{
			Id:        export.Wallet.ID,
			Currency:  export.Wallet.Currency,
			Status:    gen.ExportedWalletStatus(export.Wallet.Status),
			CreatedAt: export.Wallet.CreatedAt,
		},
		Sessions: sessions,
	}}, nil
}

func (s *Server) CloseAccount(ctx context.Context, request gen.CloseAccountRequestObject) (gen.CloseAccountResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.identity.Close(ctx, actor, identity.CloseCommand{Password: request.Body.Password}); err != nil {
		return nil, err
	}
	return gen.CloseAccount204Response{}, nil
}
