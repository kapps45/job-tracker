-- +goose Up
CREATE TABLE applications (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company     TEXT        NOT NULL,
    position    TEXT        NOT NULL,
    vacancy_url TEXT,
    salary_min  INT,
    salary_max  INT,
    status      TEXT        NOT NULL DEFAULT 'applied',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT applications_company_not_blank CHECK (btrim(company) <> ''),
    CONSTRAINT applications_position_not_blank CHECK (btrim(position) <> ''),
    CONSTRAINT applications_status_check CHECK (
        status IN ('applied', 'screening', 'technical', 'final', 'offer', 'rejected')
    ),
    CONSTRAINT applications_salary_non_negative CHECK (
        (salary_min IS NULL OR salary_min >= 0)
        AND (salary_max IS NULL OR salary_max >= 0)
    ),
    CONSTRAINT applications_salary_range CHECK (
        salary_min IS NULL OR salary_max IS NULL OR salary_min <= salary_max
    )
);

CREATE INDEX applications_status_idx ON applications (status);
CREATE INDEX applications_created_at_idx ON applications (created_at DESC);

-- +goose Down
DROP TABLE applications;
