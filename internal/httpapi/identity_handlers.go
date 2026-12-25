package httpapi

import (
	"context"
	"time"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

func (s *Server) RegisterUser(ctx context.Context, request gen.RegisterUserRequestObject) (gen.RegisterUserResponseObject, error) {
	profile, err := s.identity.Register(ctx, identity.RegisterCommand{
		PhoneNumber:          request.Body.PhoneNumber,
		FullName:             request.Body.FullName,
		Password:             request.Body.Password,
		PrivacyPolicyVersion: request.Body.PrivacyPolicyVersion,
	})
	if err != nil {
		return nil, err
	}
	return gen.RegisterUser201JSONResponse{Body: toProfile(profile)}, nil
}

func (s *Server) CreateSession(ctx context.Context, request gen.CreateSessionRequestObject) (gen.CreateSessionResponseObject, error) {
	session, err := s.identity.Login(ctx, identity.LoginCommand{
		PhoneNumber: request.Body.PhoneNumber,
		Password:    request.Body.Password,
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateSession201JSONResponse{Body: toSession(session)}, nil
}

func (s *Server) RefreshSession(ctx context.Context, request gen.RefreshSessionRequestObject) (gen.RefreshSessionResponseObject, error) {
	session, err := s.identity.Refresh(ctx, request.Body.RefreshToken)
	if err != nil {
		return nil, err
	}
	return gen.RefreshSession200JSONResponse{Body: toSession(session)}, nil
}

func (s *Server) DeleteCurrentSession(ctx context.Context, _ gen.DeleteCurrentSessionRequestObject) (gen.DeleteCurrentSessionResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.identity.Logout(ctx, actor); err != nil {
		return nil, err
	}
	return gen.DeleteCurrentSession204Response{}, nil
}

func (s *Server) GetProfile(ctx context.Context, _ gen.GetProfileRequestObject) (gen.GetProfileResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := s.identity.Profile(ctx, actor)
	if err != nil {
		return nil, err
	}
	return gen.GetProfile200JSONResponse{Body: toProfile(profile)}, nil
}

func (s *Server) SetTransactionPin(ctx context.Context, request gen.SetTransactionPinRequestObject) (gen.SetTransactionPinResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.identity.SetPIN(ctx, actor, identity.SetPINCommand{Password: request.Body.Password, PIN: request.Body.Pin}); err != nil {
		return nil, err
	}
	return gen.SetTransactionPin204Response{}, nil
}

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

func toProfile(p identity.Profile) gen.Profile {
	return gen.Profile{
		Id:          p.UserID,
		PhoneNumber: p.PhoneNumber.String(),
		FullName:    p.FullName,
		Role:        gen.ProfileRole(p.Role),
		Status:      gen.ProfileStatus(p.Status),
		WalletId:    p.WalletID,
		CreatedAt:   p.CreatedAt,
	}
}

func toSession(session identity.Session) gen.Session {
	return gen.Session{
		AccessToken:           session.AccessToken.Value,
		TokenType:             gen.Bearer,
		ExpiresIn:             int32(session.AccessToken.ExpiresIn / time.Second),
		RefreshToken:          session.RefreshToken,
		RefreshTokenExpiresAt: session.ExpiresAt,
	}
}

func (s *Server) FreezeWallet(ctx context.Context, request gen.FreezeWalletRequestObject) (gen.FreezeWalletResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.identity.Freeze(ctx, actor, identity.FreezeCommand{WalletID: request.WalletId, Reason: request.Body.Reason})
	if err != nil {
		return nil, err
	}
	return gen.FreezeWallet200JSONResponse{Body: toWalletState(state)}, nil
}

func (s *Server) UnfreezeWallet(ctx context.Context, request gen.UnfreezeWalletRequestObject) (gen.UnfreezeWalletResponseObject, error) {
	actor, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.identity.Unfreeze(ctx, actor, identity.FreezeCommand{WalletID: request.WalletId, Reason: request.Body.Reason})
	if err != nil {
		return nil, err
	}
	return gen.UnfreezeWallet200JSONResponse{Body: toWalletState(state)}, nil
}

func toWalletState(state identity.WalletState) gen.WalletState {
	return gen.WalletState{WalletId: state.WalletID, Status: gen.WalletStateStatus(state.Status), UpdatedAt: state.UpdatedAt}
}
