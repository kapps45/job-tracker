package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kapps45/job-tracker/internal/domain"
)

// ApplicationRepository is the persistence contract for applications.
// Implementations must return domain.ErrNotFound when a row is missing.
type ApplicationRepository interface {
	Create(ctx context.Context, in domain.CreateApplicationInput) (domain.Application, error)
	List(ctx context.Context) ([]domain.Application, error)
	GetByID(ctx context.Context, id uuid.UUID) (domain.Application, error)
	Update(ctx context.Context, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error)
	Delete(ctx context.Context, id uuid.UUID) error
}

const applicationColumns = `id, company, position, vacancy_url, salary_min, salary_max, status, created_at, updated_at`

const (
	queryInsertApplication = `
		INSERT INTO applications (company, position, vacancy_url, salary_min, salary_max, status)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING ` + applicationColumns

	queryListApplications = `
		SELECT ` + applicationColumns + `
		FROM applications
		ORDER BY created_at DESC, id`

	queryGetApplication = `
		SELECT ` + applicationColumns + `
		FROM applications
		WHERE id = $1`

	queryUpdateApplication = `
		UPDATE applications
		SET company = $2,
		    position = $3,
		    vacancy_url = $4,
		    salary_min = $5,
		    salary_max = $6,
		    status = $7,
		    updated_at = now()
		WHERE id = $1
		RETURNING ` + applicationColumns

	queryDeleteApplication = `DELETE FROM applications WHERE id = $1`
)

// ApplicationRepositoryPG implements ApplicationRepository on top of pgx.
type ApplicationRepositoryPG struct {
	pool *pgxpool.Pool
}

// NewApplicationRepository returns a repository backed by the given pool.
func NewApplicationRepository(pool *pgxpool.Pool) *ApplicationRepositoryPG {
	return &ApplicationRepositoryPG{pool: pool}
}

// Create inserts a new application and returns the stored row.
func (r *ApplicationRepositoryPG) Create(ctx context.Context, in domain.CreateApplicationInput) (domain.Application, error) {
	row := r.pool.QueryRow(ctx, queryInsertApplication,
		in.Company,
		in.Position,
		in.VacancyURL,
		in.SalaryMin,
		in.SalaryMax,
		string(in.Status),
	)
	return scanApplication(row, "insert application")
}

// List returns all applications, newest first.
func (r *ApplicationRepositoryPG) List(ctx context.Context) ([]domain.Application, error) {
	rows, err := r.pool.Query(ctx, queryListApplications)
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

// GetByID returns a single application or domain.ErrNotFound.
func (r *ApplicationRepositoryPG) GetByID(ctx context.Context, id uuid.UUID) (domain.Application, error) {
	row := r.pool.QueryRow(ctx, queryGetApplication, id)
	return scanApplication(row, "get application")
}

// Update replaces the mutable fields of an application and returns the stored row.
func (r *ApplicationRepositoryPG) Update(ctx context.Context, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	if in.Status == nil {
		return domain.Application{}, fmt.Errorf("update application: %w: status is required", domain.ErrValidation)
	}

	row := r.pool.QueryRow(ctx, queryUpdateApplication,
		id,
		in.Company,
		in.Position,
		in.VacancyURL,
		in.SalaryMin,
		in.SalaryMax,
		string(*in.Status),
	)
	return scanApplication(row, "update application")
}

// Delete removes an application or returns domain.ErrNotFound.
func (r *ApplicationRepositoryPG) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, queryDeleteApplication, id)
	if err != nil {
		return fmt.Errorf("delete application: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func scanApplication(row pgx.Row, op string) (domain.Application, error) {
	var (
		app    domain.Application
		status string
	)

	err := row.Scan(
		&app.ID,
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
