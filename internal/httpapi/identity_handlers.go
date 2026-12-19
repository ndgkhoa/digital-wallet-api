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
