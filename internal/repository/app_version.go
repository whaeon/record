package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/whaeon/record/internal/model"
)

// AppVersionRepository persists platform-level client releases in
// public.app_versions. It is shared by Web and mini-program clients and is
// unrelated to strategy_revisions / parser grammar versions.
type AppVersionRepository struct {
	db *sql.DB
}

func NewAppVersionRepository(db *sql.DB) *AppVersionRepository {
	return &AppVersionRepository{db: db}
}

const appVersionColumns = `id, app, platform, version, build, min_supported_version,
	api_compat_version, status, force_update, release_notes, published_at, created_at, created_by`

func scanAppVersion(scanner interface{ Scan(...any) error }) (*model.AppVersion, error) {
	var v model.AppVersion
	if err := scanner.Scan(
		&v.ID, &v.App, &v.Platform, &v.Version, &v.Build, &v.MinSupportedVersion,
		&v.APICompatVersion, &v.Status, &v.ForceUpdate, &v.ReleaseNotes,
		&v.PublishedAt, &v.CreatedAt, &v.CreatedBy,
	); err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *AppVersionRepository) Create(ctx context.Context, v *model.AppVersion) error {
	return q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO public.app_versions
		 (app, platform, version, build, min_supported_version, api_compat_version,
		  status, force_update, release_notes, published_at, created_at, created_by)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 RETURNING `+appVersionColumns,
		v.App, v.Platform, v.Version, v.Build, v.MinSupportedVersion, v.APICompatVersion,
		v.Status, v.ForceUpdate, v.ReleaseNotes, v.PublishedAt, v.CreatedAt, v.CreatedBy,
	).Scan(
		&v.ID, &v.App, &v.Platform, &v.Version, &v.Build, &v.MinSupportedVersion,
		&v.APICompatVersion, &v.Status, &v.ForceUpdate, &v.ReleaseNotes,
		&v.PublishedAt, &v.CreatedAt, &v.CreatedBy,
	)
}

func (r *AppVersionRepository) Get(ctx context.Context, id int64) (*model.AppVersion, error) {
	v, err := scanAppVersion(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+appVersionColumns+` FROM public.app_versions WHERE id = $1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return v, err
}

func (r *AppVersionRepository) List(ctx context.Context, app, platform, status string) ([]model.AppVersion, error) {
	query := `SELECT ` + appVersionColumns + ` FROM public.app_versions WHERE TRUE`
	args := make([]any, 0, 3)
	if app != "" {
		args = append(args, app)
		query += fmt.Sprintf(` AND app = $%d`, len(args))
	}
	if platform != "" {
		args = append(args, platform)
		query += fmt.Sprintf(` AND platform = $%d`, len(args))
	}
	if status != "" {
		args = append(args, status)
		query += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	query += ` ORDER BY app ASC, platform ASC,
		CASE status WHEN 'active' THEN 0 WHEN 'draft' THEN 1 ELSE 2 END, id DESC`
	rows, err := q(ctx, r.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.AppVersion, 0)
	for rows.Next() {
		v, serr := scanAppVersion(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func (r *AppVersionRepository) Update(ctx context.Context, v *model.AppVersion) (*model.AppVersion, error) {
	updated, err := scanAppVersion(q(ctx, r.db).QueryRowContext(ctx,
		`UPDATE public.app_versions
		 SET build = $2, min_supported_version = $3, api_compat_version = $4,
		     force_update = $5, release_notes = $6
		 WHERE id = $1
		 RETURNING `+appVersionColumns,
		v.ID, v.Build, v.MinSupportedVersion, v.APICompatVersion, v.ForceUpdate, v.ReleaseNotes,
	))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return updated, err
}

// Publish makes the target row active and archives any previous active row for
// the same app/platform in one transaction. Publishing an archived row is the
// rollback path. The partial unique index is the final guarantee that at most
// one active row exists per app/platform.
func (r *AppVersionRepository) Publish(ctx context.Context, id int64, publishedAt string) (*model.AppVersion, error) {
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var app, platform string
	err = tx.QueryRowContext(ctx,
		`SELECT app, platform FROM public.app_versions WHERE id = $1`, id,
	).Scan(&app, &platform)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Serialize publish/rollback for the same app/platform, including concurrent
	// first publishes, before changing statuses.
	if _, err := tx.ExecContext(ctx,
		`SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`,
		"app_versions:"+app+":"+platform,
	); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE public.app_versions
		 SET status = 'archived'
		 WHERE app = $1 AND platform = $2 AND status = 'active' AND id <> $3`,
		app, platform, id,
	); err != nil {
		return nil, err
	}
	updated, err := scanAppVersion(tx.QueryRowContext(ctx,
		`UPDATE public.app_versions
		 SET status = 'active', published_at = $2
		 WHERE id = $1
		 RETURNING `+appVersionColumns,
		id, publishedAt,
	))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

func (r *AppVersionRepository) Archive(ctx context.Context, id int64) (*model.AppVersion, error) {
	updated, err := scanAppVersion(q(ctx, r.db).QueryRowContext(ctx,
		`UPDATE public.app_versions SET status = 'archived' WHERE id = $1
		 RETURNING `+appVersionColumns, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return updated, err
}

func (r *AppVersionRepository) Active(ctx context.Context, app, platform string) (*model.AppVersion, error) {
	v, err := scanAppVersion(q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+appVersionColumns+` FROM public.app_versions
		 WHERE app = $1 AND platform = $2 AND status = 'active'
		 ORDER BY id DESC LIMIT 1`, app, platform))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return v, err
}
