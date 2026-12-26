package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kapps45/job-tracker/internal/domain"
	"github.com/kapps45/job-tracker/internal/service"
)

// ApplicationRepositoryPG implements the service.ApplicationRepository
// contract on top of pgx. Every query is scoped by user_id, so rows owned by
// another user are indistinguishable from missing ones.
type ApplicationRepositoryPG struct {
	pool *pgxpool.Pool
}

const applicationColumns = `id, user_id, company, position, vacancy_url, salary_min, salary_max, status, created_at, updated_at`

const (
	queryInsertApplication = `
		INSERT INTO applications (user_id, company, position, vacancy_url, salary_min, salary_max, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING ` + applicationColumns

	queryListApplications = `
		SELECT ` + applicationColumns + `
		FROM applications
		WHERE user_id = $1 AND ($2::text IS NULL OR status = $2)
		ORDER BY created_at DESC, id`

	queryGetApplication = `
		SELECT ` + applicationColumns + `
		FROM applications
		WHERE id = $1 AND user_id = $2`

	queryUpdateApplication = `
		UPDATE applications
		SET company = $3,
		    position = $4,
		    vacancy_url = COALESCE($5, vacancy_url),
		    salary_min = COALESCE($6, salary_min),
		    salary_max = COALESCE($7, salary_max),
		    status = COALESCE($8, status),
		    updated_at = now()
		WHERE id = $1 AND user_id = $2
		RETURNING ` + applicationColumns

	queryDeleteApplication = `DELETE FROM applications WHERE id = $1 AND user_id = $2`
)

// NewApplicationRepository returns a repository backed by the given pool.
func NewApplicationRepository(pool *pgxpool.Pool) *ApplicationRepositoryPG {
	return &ApplicationRepositoryPG{pool: pool}
}

// Create inserts a new application owned by userID and returns the stored row.
func (r *ApplicationRepositoryPG) Create(ctx context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error) {
	row := r.pool.QueryRow(ctx, queryInsertApplication,
		userID,
		in.Company,
		in.Position,
		in.VacancyURL,
		in.SalaryMin,
		in.SalaryMax,
		string(in.Status),
	)
	return scanApplication(row, "insert application")
}

// List returns applications of userID, newest first. A non-nil status filters
// the result by pipeline stage.
func (r *ApplicationRepositoryPG) List(ctx context.Context, userID uuid.UUID, status *domain.Status) ([]domain.Application, error) {
	rows, err := r.pool.Query(ctx, queryListApplications, userID, statusValue(status))
	if err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	defer rows.Close()

	applications := make([]domain.Application, 0)
	for rows.Next() {
		app, scanErr := scanApplication(rows, "list applications")
		if scanErr != nil {
			return nil, scanErr
		}
		applications = append(applications, app)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}

	return applications, nil
}

// GetByID returns a single application owned by userID or domain.ErrNotFound.
func (r *ApplicationRepositoryPG) GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error) {
	row := r.pool.QueryRow(ctx, queryGetApplication, id, userID)
	return scanApplication(row, "get application")
}

// WithinTx runs fn inside a single transaction. The transaction is rolled back
// on any error and committed only when fn returns nil.
func (r *ApplicationRepositoryPG) WithinTx(ctx context.Context, fn func(tx service.ApplicationTx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin application tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := fn(&applicationTx{tx: tx}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit application tx: %w", err)
	}
	return nil
}

type applicationTx struct {
	tx pgx.Tx
}

// GetApplicationForUpdate locks the application row owned by userID so that
// concurrent updates and stage inserts serialize on it.
func (t *applicationTx) GetApplicationForUpdate(ctx context.Context, userID, id uuid.UUID) (domain.Application, error) {
	row := t.tx.QueryRow(ctx, queryGetApplicationForUpdate, id, userID)
	return scanApplication(row, "lock application")
}

// UpdateApplication replaces the mutable fields of an application owned by
// userID and returns the stored row. Nil optional fields and a nil status are
// carried over by COALESCE, so the whole update is a single atomic statement.
func (t *applicationTx) UpdateApplication(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	row := t.tx.QueryRow(ctx, queryUpdateApplication,
		id,
		userID,
		in.Company,
		in.Position,
		in.VacancyURL,
		in.SalaryMin,
		in.SalaryMax,
		statusValue(in.Status),
	)
	return scanApplication(row, "update application")
}

// Delete removes an application owned by userID or returns domain.ErrNotFound.
func (r *ApplicationRepositoryPG) Delete(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, queryDeleteApplication, id, userID)
	if err != nil {
		return fmt.Errorf("delete application: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// statusValue converts an optional service-validated status to a nullable SQL
// argument; nil means "keep the current status" (COALESCE in the query).
func statusValue(status *domain.Status) *string {
	if status == nil {
		return nil
	}
	s := string(*status)
	return &s
}

func scanApplication(row pgx.Row, op string) (domain.Application, error) {
	var (
		app    domain.Application
		status string
	)

	err := row.Scan(
		&app.ID,
		&app.UserID,
		&app.Company,
		&app.Position,
		&app.VacancyURL,
		&app.SalaryMin,
		&app.SalaryMax,
		&status,
		&app.CreatedAt,
		&app.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Application{}, domain.ErrNotFound
		}
		return domain.Application{}, fmt.Errorf("%s: %w", op, err)
	}

	app.Status = domain.Status(status)
	return app, nil
}
