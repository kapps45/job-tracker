package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/kapps45/job-tracker/internal/domain"
)

type fakeUserRepo struct {
	mu    sync.Mutex
	users map[string]domain.User
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{users: map[string]domain.User{}}
}

func (f *fakeUserRepo) Create(_ context.Context, email, passwordHash string) (domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.users[email]; exists {
		return domain.User{}, domain.ErrConflict
	}
	user := domain.User{ID: uuid.New(), Email: email, PasswordHash: passwordHash, CreatedAt: time.Now()}
	f.users[email] = user
	return user, nil
}

func (f *fakeUserRepo) GetByEmail(_ context.Context, email string) (domain.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	user, exists := f.users[email]
	if !exists {
		return domain.User{}, domain.ErrNotFound
	}
	return user, nil
}

func newTestAuthService(t *testing.T) (AuthService, *fakeUserRepo) {
	t.Helper()
	repo := newFakeUserRepo()
	return NewAuthService(repo, NewTokenManager("test-secret")), repo
}

func TestRegisterHashesPassword(t *testing.T) {
	svc, repo := newTestAuthService(t)

	user, err := svc.Register(context.Background(), domain.RegisterInput{
		Email:    "  User@Example.com ",
		Password: "password123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user.Email != "user@example.com" {
		t.Fatalf("email not normalized: %q", user.Email)
	}
	if user.PasswordHash != "" {
		t.Fatal("register response exposes password hash")
	}

	stored := repo.users["user@example.com"]
	if stored.PasswordHash == "password123" {
		t.Fatal("password stored in plain text")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("password123")); err != nil {
		t.Fatalf("stored hash does not match password: %v", err)
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	svc, _ := newTestAuthService(t)
	in := domain.RegisterInput{Email: "user@example.com", Password: "password123"}
	if _, err := svc.Register(context.Background(), in); err != nil {
		t.Fatalf("first register: %v", err)
	}
	_, err := svc.Register(context.Background(), in)
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	svc, _ := newTestAuthService(t)
	for _, tc := range []struct {
		name string
		in   domain.RegisterInput
	}{
		{name: "empty email", in: domain.RegisterInput{Email: "", Password: "password123"}},
		{name: "invalid email", in: domain.RegisterInput{Email: "not-an-email", Password: "password123"}},
		{name: "short password", in: domain.RegisterInput{Email: "user@example.com", Password: "123"}},
		{name: "seven char password", in: domain.RegisterInput{Email: "user@example.com", Password: "1234567"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Register(context.Background(), tc.in)
			if !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("expected ErrValidation, got %v", err)
			}
		})
	}
}

func TestLoginValidation(t *testing.T) {
	svc, _ := newTestAuthService(t)

	for _, tc := range []struct {
		name string
		in   domain.LoginInput
	}{
		{name: "invalid email", in: domain.LoginInput{Email: "not-an-email", Password: "password123"}},
		{name: "short password", in: domain.LoginInput{Email: "user@example.com", Password: "1234567"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Login(context.Background(), tc.in)
			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected ValidationError, got %v", err)
			}
		})
	}
}

func TestLogin(t *testing.T) {
	svc, _ := newTestAuthService(t)
	in := domain.RegisterInput{Email: "user@example.com", Password: "password123"}
	user, err := svc.Register(context.Background(), in)
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	token, err := svc.Login(context.Background(), domain.LoginInput{Email: "USER@example.com", Password: "password123"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	userID, err := NewTokenManager("test-secret").Parse(token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if userID != user.ID {
		t.Fatalf("token user id = %s, want %s", userID, user.ID)
	}
}

func TestLoginFailuresAreUniform(t *testing.T) {
	svc, _ := newTestAuthService(t)
	if _, err := svc.Register(context.Background(), domain.RegisterInput{Email: "user@example.com", Password: "password123"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	_, wrongPasswordErr := svc.Login(context.Background(), domain.LoginInput{Email: "user@example.com", Password: "wrong-password"})
	_, unknownEmailErr := svc.Login(context.Background(), domain.LoginInput{Email: "other@example.com", Password: "password123"})

	for _, err := range []error{wrongPasswordErr, unknownEmailErr} {
		if !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	}
	if wrongPasswordErr.Error() != unknownEmailErr.Error() {
		t.Fatalf("login errors differ: %q vs %q", wrongPasswordErr, unknownEmailErr)
	}
}

func TestTokenManagerRejectsInvalidTokens(t *testing.T) {
	manager := NewTokenManager("test-secret")
	userID := uuid.New()

	t.Run("wrong secret", func(t *testing.T) {
		token, err := NewTokenManager("other-secret").Generate(userID)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if _, err := manager.Parse(token); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("expired", func(t *testing.T) {
		claims := tokenClaims{
			UserID: userID.String(),
			RegisteredClaims: jwt.RegisteredClaims{
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
			},
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("test-secret"))
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		if _, err := manager.Parse(token); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("wrong algorithm", func(t *testing.T) {
		claims := tokenClaims{
			UserID: userID.String(),
			RegisteredClaims: jwt.RegisteredClaims{
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			},
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString([]byte("test-secret"))
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		if _, err := manager.Parse(token); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("garbage", func(t *testing.T) {
		if _, err := manager.Parse("not-a-token"); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})
}
