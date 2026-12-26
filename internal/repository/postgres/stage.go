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

// StageRepositoryPG implements service.StageRepository on top of pgx.
type StageRepositoryPG struct {
	pool *pgxpool.Pool
}

const stageColumns = `id, application_id, stage_type, stage_date, result, notes, created_at`

const (
	queryGetApplicationForUpdate = `
		SELECT ` + applicationColumns + `
		FROM applications
		WHERE id = $1 AND user_id = $2
		FOR UPDATE`

	queryInsertStage = `
		INSERT INTO stages (application_id, stage_type, stage_date, result, notes)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING ` + stageColumns

	queryUpdateApplicationStatus = `
		UPDATE applications
		SET status = $2,
		    updated_at = now()
		WHERE id = $1
		RETURNING ` + applicationColumns

	queryListStages = `
		SELECT ` + stageColumns + `
		FROM stages
		WHERE application_id = $1
		ORDER BY stage_date ASC, id ASC`

	queryLockApplicationForShare = `
		SELECT id
		FROM applications
		WHERE id = $1 AND user_id = $2
		FOR SHARE`
)

// NewStageRepository returns a stage repository backed by the given pool.
func NewStageRepository(pool *pgxpool.Pool) *StageRepositoryPG {
	return &StageRepositoryPG{pool: pool}
}

// WithinTx runs fn inside a single transaction. The transaction is rolled back
// on any error and committed only when fn returns nil.
func (r *StageRepositoryPG) WithinTx(ctx context.Context, fn func(tx service.StageTx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin stage tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := fn(&stageTx{tx: tx}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit stage tx: %w", err)
	}
	return nil
}

// ListByApplication returns stages of an application owned by userID ordered
// by stage_date ascending. Returns domain.ErrNotFound when the application is
// missing or belongs to another user.
func (r *StageRepositoryPG) ListByApplication(ctx context.Context, userID, applicationID uuid.UUID) ([]domain.Stage, error) {
	// The ownership check and the stage read share one transaction: the
	// FOR SHARE row lock keeps the application alive until the list is read,
	// so a concurrent DELETE can not slip in between the check and the query.
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin list stages tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var lockedID uuid.UUID
	err = tx.QueryRow(ctx, queryLockApplicationForShare, applicationID, userID).Scan(&lockedID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("check application ownership: %w", err)
	}

	stages, err := listStages(ctx, tx, applicationID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit list stages tx: %w", err)
	}

	return stages, nil
}

func listStages(ctx context.Context, tx pgx.Tx, applicationID uuid.UUID) ([]domain.Stage, error) {
	rows, err := tx.Query(ctx, queryListStages, applicationID)
	if err != nil {
		return nil, fmt.Errorf("list stages: %w", err)
	}
	defer rows.Close()

	stages := make([]domain.Stage, 0)
	for rows.Next() {
		stage, scanErr := scanStage(rows, "list stages")
		if scanErr != nil {
			return nil, scanErr
		}
		stages = append(stages, stage)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list stages: %w", err)
	}

	return stages, nil
}

type stageTx struct {
	tx pgx.Tx
}

func (t *stageTx) GetApplicationForUpdate(ctx context.Context, userID, applicationID uuid.UUID) (domain.Application, error) {
	row := t.tx.QueryRow(ctx, queryGetApplicationForUpdate, applicationID, userID)
	return scanApplication(row, "lock application")
}

func (t *stageTx) CreateStage(ctx context.Context, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error) {
	row := t.tx.QueryRow(ctx, queryInsertStage,
		applicationID,
		string(in.StageType),
		in.StageDate,
		in.Result,
		in.Notes,
	)
	return scanStage(row, "insert stage")
}

func (t *stageTx) UpdateApplicationStatus(ctx context.Context, applicationID uuid.UUID, status domain.Status) (domain.Application, error) {
	row := t.tx.QueryRow(ctx, queryUpdateApplicationStatus, applicationID, string(status))
	return scanApplication(row, "update application status")
}

func scanStage(row pgx.Row, op string) (domain.Stage, error) {
	var (
		stage     domain.Stage
		stageType string
	)

	err := row.Scan(
		&stage.ID,
		&stage.ApplicationID,
		&stageType,
		&stage.StageDate,
		&stage.Result,
		&stage.Notes,
		&stage.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Stage{}, domain.ErrNotFound
		}
		return domain.Stage{}, fmt.Errorf("%s: %w", op, err)
	}

	stage.StageType = domain.StageType(stageType)
	return stage, nil
}
