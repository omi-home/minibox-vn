package api

import (
	"context"

	"minibox/pkg/apperr"
	"minibox/pkg/currentuser"
	"minibox/services/identity/internal/api/gen"
	"minibox/services/identity/internal/app/command"
)

// EnrollMfa bắt đầu đăng ký MFA cho tài khoản trong access token.
// Route khai preMFA trong routes nên context luôn có người dùng khi tới đây.
func (s *server) EnrollMfa(ctx context.Context, _ gen.EnrollMfaRequestObject) (gen.EnrollMfaResponseObject, error) {
	u, ok := currentuser.From(ctx)
	if !ok {
		return nil, apperr.New(apperr.Unauthorized, "unauthorized", "Access token thiếu hoặc không hợp lệ.")
	}
	out, err := s.deps.EnrollMFA.Handle(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return gen.EnrollMfa200JSONResponse{Secret: out.Secret, OtpauthUri: out.URI}, nil
}

// ConfirmMfa xác nhận đăng ký MFA bằng mã TOTP đầu tiên rồi trả mã khôi phục
// kèm cặp token có MFA.
func (s *server) ConfirmMfa(ctx context.Context, req gen.ConfirmMfaRequestObject) (gen.ConfirmMfaResponseObject, error) {
	out, err := s.deps.ConfirmMFA.Handle(ctx, command.ConfirmMFAInput{RefreshToken: req.Body.RefreshToken, Code: req.Body.Code})
	if err != nil {
		return nil, err
	}
	return gen.ConfirmMfa200JSONResponse{
		RecoveryCodes: out.RecoveryCodes,
		Tokens:        tokenPair(out.Tokens),
	}, nil
}

// VerifyMfa xác minh MFA cho phiên rồi trả cặp token có MFA.
func (s *server) VerifyMfa(ctx context.Context, req gen.VerifyMfaRequestObject) (gen.VerifyMfaResponseObject, error) {
	t, err := s.deps.VerifyMFA.Handle(ctx, command.VerifyMFAInput{RefreshToken: req.Body.RefreshToken, Code: req.Body.Code})
	if err != nil {
		return nil, err
	}
	return gen.VerifyMfa200JSONResponse(tokenPair(t)), nil
}
