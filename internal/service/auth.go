package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/kapps45/job-tracker/internal/domain"
)

const (
	tokenTTL           = 24 * time.Hour
	minPasswordLength  = 8
	bcryptHashCost     = bcrypt.DefaultCost
	unauthorizedReason = "invalid email or password"
)

// AuthService holds registration and login rules.
type AuthService interface {
	Register(ctx context.Context, in domain.RegisterInput) (domain.User, error)
	Login(ctx context.Context, in domain.LoginInput) (string, error)
}

// UserRepository is the persistence contract the auth service depends on.
// Create must return domain.ErrConflict when the email is already taken.
// GetByEmail must return domain.ErrNotFound when the user is missing.
type UserRepository interface {
	Create(ctx context.Context, email, passwordHash string) (domain.User, error)
	GetByEmail(ctx context.Context, email string) (domain.User, error)
}

type authService struct {
	users  UserRepository
	tokens *TokenManager
}

// NewAuthService builds the auth service on top of the user repository and
// the shared token manager.
func NewAuthService(users UserRepository, tokens *TokenManager) AuthService {
	return &authService{users: users, tokens: tokens}
}

func (s *authService) Register(ctx context.Context, in domain.RegisterInput) (domain.User, error) {
	email, err := validateCredentials(in.Email, in.Password)
	if err != nil {
		return domain.User{}, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptHashCost)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.users.Create(ctx, email, string(hash))
	if err != nil {
		return domain.User{}, err
	}
	// Never expose the hash to the caller.
	user.PasswordHash = ""
	return user, nil
}

func (s *authService) Login(ctx context.Context, in domain.LoginInput) (string, error) {
	email, err := validateCredentials(in.Email, in.Password)
	if err != nil {
		return "", err
	}

	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", invalidCredentialsError()
		}
		return "", err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(in.Password)); err != nil {
		return "", invalidCredentialsError()
	}

	return s.tokens.Generate(user.ID)
}

func invalidCredentialsError() error {
	return fmt.Errorf("%w: %s", domain.ErrUnauthorized, unauthorizedReason)
}

// validateCredentials validates email and password together and reports all
// field violations at once.
func validateCredentials(rawEmail, password string) (string, error) {
	fields := make(map[string]string)

	email := strings.ToLower(strings.TrimSpace(rawEmail))
	switch {
	case email == "":
		fields["email"] = "is required"
	case !isValidEmail(email):
		fields["email"] = "must be a valid email address"
	}
	if utf8.RuneCountInString(password) < minPasswordLength {
		fields["password"] = fmt.Sprintf("must be at least %d characters", minPasswordLength)
	}

	if len(fields) > 0 {
		return "", &domain.ValidationError{Fields: fields}
	}
	return email, nil
}

func isValidEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email
}

// TokenManager issues and validates HS256 JWT tokens with the user id in the
// "user_id" claim.
type TokenManager struct {
	secret []byte
}

// NewTokenManager returns a token manager signing tokens with the given secret.
func NewTokenManager(secret string) *TokenManager {
	return &TokenManager{secret: []byte(secret)}
}

type tokenClaims struct {
	UserID string `json:"user_id"`
	jwt.RegisteredClaims
}

// Generate issues a token for userID valid for 24 hours.
func (m *TokenManager) Generate(userID uuid.UUID) (string, error) {
	now := time.Now()
	claims := tokenClaims{
		UserID: userID.String(),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(tokenTTL)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	return signed, nil
}

// Parse validates the token signature, algorithm and expiry and returns the
// user id from its claims. Any failure is reported as domain.ErrUnauthorized.
func (m *TokenManager) Parse(tokenString string) (uuid.UUID, error) {
	claims := &tokenClaims{}
	_, err := jwt.ParseWithClaims(tokenString, claims,
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return m.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: invalid user_id claim", domain.ErrUnauthorized)
	}
	return userID, nil
}
