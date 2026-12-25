package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kapps45/job-tracker/internal/domain"
)

const pgUniqueViolation = "23505"

// UserRepositoryPG implements the service.UserRepository contract on top of
// pgx.
type UserRepositoryPG struct {
	pool *pgxpool.Pool
}

const userColumns = `id, email, password_hash, created_at`

const (
	queryInsertUser = `
		INSERT INTO users (email, password_hash)
		VALUES ($1, $2)
		RETURNING ` + userColumns

	queryGetUserByEmail = `
		SELECT ` + userColumns + `
		FROM users
		WHERE email = $1`
)

// NewUserRepository returns a repository backed by the given pool.
func NewUserRepository(pool *pgxpool.Pool) *UserRepositoryPG {
	return &UserRepositoryPG{pool: pool}
}

// Create inserts a new user, translating a duplicate email into
// domain.ErrConflict.
func (r *UserRepositoryPG) Create(ctx context.Context, email, passwordHash string) (domain.User, error) {
	row := r.pool.QueryRow(ctx, queryInsertUser, email, passwordHash)

	user, err := scanUser(row, "insert user")
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return domain.User{}, fmt.Errorf("%w: email %q is already registered", domain.ErrConflict, email)
		}
		return domain.User{}, err
	}
	return user, nil
}

// GetByEmail returns the user with the given email or domain.ErrNotFound.
func (r *UserRepositoryPG) GetByEmail(ctx context.Context, email string) (domain.User, error) {
	row := r.pool.QueryRow(ctx, queryGetUserByEmail, email)
	return scanUser(row, "get user by email")
}

func scanUser(row pgx.Row, op string) (domain.User, error) {
	var user domain.User
	err := row.Scan(&user.ID, &user.Email, &user.PasswordHash, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("%s: %w", op, err)
	}
	return user, nil
}
