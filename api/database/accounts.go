package database

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrAliasTaken    = errors.New("short alias is already in use")
	ErrLinkMissing   = errors.New("short link was not found or expired")
	ErrQuotaExceeded = errors.New("link creation quota exceeded")
)

const accountSchema = `
CREATE TABLE IF NOT EXISTS curly_links (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id text NOT NULL,
    alias text NOT NULL,
    target text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    clicks bigint NOT NULL DEFAULT 0,
    current_alias boolean NOT NULL DEFAULT true
);
ALTER TABLE curly_links ADD COLUMN IF NOT EXISTS blocked boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS curly_links_alias ON curly_links (alias) WHERE current_alias;
CREATE INDEX IF NOT EXISTS curly_links_owner ON curly_links (owner_id, id DESC);
CREATE INDEX IF NOT EXISTS curly_links_owner_recent ON curly_links (owner_id, created_at);
`

type Accounts struct {
	pool *pgxpool.Pool
}

type LinkStats struct {
	ID        int64     `json:"id"`
	Alias     string    `json:"alias"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	Clicks    int64     `json:"clicks"`
	Active    bool      `json:"active"`
	Blocked   bool      `json:"blocked"`
	OwnerID   string    `json:"owner_id,omitempty"`
}

type Dashboard struct {
	Links   []LinkStats `json:"links"`
	Total   int64       `json:"total"`
	Active  int64       `json:"active"`
	Blocked int64       `json:"blocked,omitempty"`
	Clicks  int64       `json:"clicks"`
	Next    int64       `json:"next"`
}

type Allowance struct {
	Remaining int
	Reset     time.Duration
}

func OpenAccounts(ctx context.Context, dsn string) (*Accounts, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	config.MaxConns = 5
	config.ConnConfig.ConnectTimeout = 5 * time.Second

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}

	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(4573869683)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, accountSchema)
		return err
	})
	if err != nil {
		pool.Close()
		return nil, errors.New("could not initialize the PostgreSQL link store")
	}
	return &Accounts{pool: pool}, nil
}

func (a *Accounts) Close() {
	a.pool.Close()
}

func (a *Accounts) Create(ctx context.Context, owner, alias, target string, expiry time.Duration, quota int) (Allowance, error) {
	var allowance Allowance
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		// Serialize creation for this owner so simultaneous requests share one quota.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", owner); err != nil {
			return err
		}
		var used int
		var resetSeconds int64
		err := tx.QueryRow(ctx, `
			SELECT count(*), coalesce(ceil(extract(epoch FROM min(created_at) + interval '30 minutes' - now())), 1800)::bigint
			FROM curly_links WHERE owner_id = $1 AND created_at > now() - interval '30 minutes'
		`, owner).Scan(&used, &resetSeconds)
		if err != nil {
			return err
		}
		allowance = Allowance{Remaining: max(0, quota-used), Reset: time.Duration(resetSeconds) * time.Second}
		if allowance.Remaining == 0 {
			return ErrQuotaExceeded
		}

		// Retire the expired alias while keeping its history visible to the original owner.
		if _, err := tx.Exec(ctx, `
			UPDATE curly_links SET current_alias = false WHERE alias = $1 AND current_alias AND expires_at <= now()
		`, alias); err != nil {
			return err
		}
		inserted, err := tx.Exec(ctx, `
			INSERT INTO curly_links (owner_id, alias, target, expires_at)
			VALUES ($1, $2, $3, now() + $4::bigint * interval '1 second')
			ON CONFLICT (alias) WHERE current_alias DO NOTHING
		`, owner, alias, target, int64(expiry/time.Second))
		if err != nil {
			return err
		}
		if inserted.RowsAffected() == 0 {
			return ErrAliasTaken
		}
		allowance.Remaining--
		return nil
	})
	return allowance, err
}

func (a *Accounts) Resolve(ctx context.Context, alias string, count bool) (string, error) {
	statement := "SELECT target FROM curly_links WHERE alias = $1 AND current_alias AND NOT blocked AND expires_at > now()"
	if count {
		statement = "UPDATE curly_links SET clicks = clicks + 1 WHERE alias = $1 AND current_alias AND NOT blocked AND expires_at > now() RETURNING target"
	}
	var target string
	err := a.pool.QueryRow(ctx, statement, alias).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLinkMissing
	}
	return target, err
}

func (a *Accounts) Dashboard(ctx context.Context, owner string, before int64) (Dashboard, error) {
	const pageSize = 25
	result := Dashboard{Links: make([]LinkStats, 0, pageSize+1)}
	err := a.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE current_alias AND NOT blocked AND expires_at > now()), coalesce(sum(clicks), 0)::bigint
		FROM curly_links WHERE owner_id = $1
	`, owner).Scan(&result.Total, &result.Active, &result.Clicks)
	if err != nil {
		return result, err
	}
	rows, err := a.pool.Query(ctx, `
		SELECT id, alias, target, expires_at, clicks, current_alias AND NOT blocked AND expires_at > now(), blocked
		FROM curly_links WHERE owner_id = $1 AND ($2::bigint = 0 OR id < $2)
		ORDER BY id DESC LIMIT $3
	`, owner, before, pageSize+1)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var link LinkStats
		if err := rows.Scan(&link.ID, &link.Alias, &link.URL, &link.ExpiresAt, &link.Clicks, &link.Active, &link.Blocked); err != nil {
			return result, err
		}
		result.Links = append(result.Links, link)
	}
	if len(result.Links) > pageSize {
		result.Links = result.Links[:pageSize]
		result.Next = result.Links[pageSize-1].ID
	}
	return result, rows.Err()
}

func (a *Accounts) ModerationLinks(ctx context.Context, before int64, status, query string) (Dashboard, error) {
	const pageSize = 25
	result := Dashboard{Links: make([]LinkStats, 0, pageSize+1)}
	err := a.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE current_alias AND NOT blocked AND expires_at > now()),
		       count(*) FILTER (WHERE blocked),
		       coalesce(sum(clicks), 0)::bigint
		FROM curly_links
	`).Scan(&result.Total, &result.Active, &result.Blocked, &result.Clicks)
	if err != nil {
		return result, err
	}
	rows, err := a.pool.Query(ctx, `
		SELECT id, owner_id, alias, target, expires_at, clicks,
		       current_alias AND NOT blocked AND expires_at > now(), blocked
		FROM curly_links
		WHERE ($1::bigint = 0 OR id < $1)
		  AND ($2 = '' OR ($2 = 'active' AND current_alias AND NOT blocked AND expires_at > now()) OR ($2 = 'blocked' AND blocked))
		  AND ($3 = '' OR strpos(lower(alias), lower($3)) > 0 OR strpos(lower(target), lower($3)) > 0 OR strpos(lower(owner_id), lower($3)) > 0)
		ORDER BY id DESC LIMIT $4
	`, before, status, query, pageSize+1)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var link LinkStats
		if err := rows.Scan(&link.ID, &link.OwnerID, &link.Alias, &link.URL, &link.ExpiresAt, &link.Clicks, &link.Active, &link.Blocked); err != nil {
			return result, err
		}
		result.Links = append(result.Links, link)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(result.Links) > pageSize {
		result.Links = result.Links[:pageSize]
		result.Next = result.Links[pageSize-1].ID
	}
	return result, nil
}

func (a *Accounts) SetBlocked(ctx context.Context, id int64, blocked bool) error {
	result, err := a.pool.Exec(ctx, "UPDATE curly_links SET blocked = $2 WHERE id = $1", id, blocked)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrLinkMissing
	}
	return nil
}
