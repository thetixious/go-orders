package handler

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	operator      = "operator"
	reader        = "reader"
	tokenLifetime = 15 * time.Minute
)

type Access struct {
	key       []byte
	passwords map[string]string
}

type principalKey struct{}

type loginInput struct {
	Username string `json:"username" binding:"required" example:"operator"`
	Password string `json:"password" binding:"required" format:"password"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in" example:"900"`
	TokenType   string `json:"token_type" example:"Bearer"`
}

func NewAccess(secret, operatorPassword, readerPassword string) (*Access, error) {
	if len(secret) < 32 || len(operatorPassword) < 16 || len(readerPassword) < 16 {
		return nil, errors.New("JWT_SECRET (32+ bytes), OPERATOR_PASSWORD and READER_PASSWORD (16+ bytes each) are required")
	}
	if secret == operatorPassword || secret == readerPassword || operatorPassword == readerPassword {
		return nil, errors.New("use different passwords and signing key")
	}
	return &Access{key: []byte(secret), passwords: map[string]string{operator: operatorPassword, reader: readerPassword}}, nil
}

// token godoc
// @Summary Получить JWT на 15 минут
// @Description operator управляет заказами, reader читает заказы. Корзина личная у каждой учётной записи.
// @Tags auth
// @Accept json
// @Produce json
// @Param credentials body loginInput true "Учётные данные"
// @Success 200 {object} tokenResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/auth/token [post]
func (a *Access) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var input loginInput
	if !readJSON(w, r, &input) {
		return
	}
	expected, ok := a.passwords[input.Username]
	if !ok || subtle.ConstantTimeCompare([]byte(expected), []byte(input.Password)) != 1 {
		writeError(w, 401, "INVALID_CREDENTIALS", "invalid credentials")
		return
	}
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Issuer: "orders-api", Audience: jwt.ClaimStrings{"orders"}, Subject: input.Username,
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(tokenLifetime)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.key)
	if err != nil {
		writeInternalError(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: token, TokenType: "Bearer", ExpiresIn: int(tokenLifetime.Seconds())})
}

func (a *Access) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			unauthorized(w)
			return
		}
		claims := new(jwt.RegisteredClaims)
		tok, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return a.key, nil },
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithExpirationRequired(), jwt.WithIssuer("orders-api"), jwt.WithAudience("orders"))
		if err != nil || !tok.Valid || a.passwords[claims.Subject] == "" {
			unauthorized(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, claims.Subject)))
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "valid bearer token required")
}

func requireOperator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(principalKey{}) != operator {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "operator required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
