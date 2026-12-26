-- +goose Up
CREATE TABLE stages (
    id             UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id UUID        NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    stage_type     TEXT        NOT NULL,
    stage_date     TIMESTAMPTZ NOT NULL,
    result         TEXT,
    notes          TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX stages_application_id_idx ON stages (application_id);

-- +goose Down
DROP INDEX stages_application_id_idx;
DROP TABLE stages;
