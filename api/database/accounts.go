package database

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrAliasTaken     = errors.New("short alias is already in use")
	ErrLinkMissing    = errors.New("short link was not found or expired")
	ErrSessionMissing = errors.New("admin session not found or expired")
)

const AdminSessionDuration = 7 * 24 * time.Hour

const accountSchema = `
CREATE TABLE IF NOT EXISTS curly_links (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id text NOT NULL DEFAULT '',
    alias text NOT NULL,
    target text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    clicks bigint NOT NULL DEFAULT 0,
    current_alias boolean NOT NULL DEFAULT true
);
ALTER TABLE curly_links ALTER COLUMN owner_id SET DEFAULT '';
ALTER TABLE curly_links ADD COLUMN IF NOT EXISTS blocked boolean NOT NULL DEFAULT false;
ALTER TABLE curly_links ADD COLUMN IF NOT EXISTS disabled_at timestamptz;
ALTER TABLE curly_links ADD COLUMN IF NOT EXISTS manage_token_hash bytea;
CREATE UNIQUE INDEX IF NOT EXISTS curly_links_alias ON curly_links (alias) WHERE current_alias;

CREATE TABLE IF NOT EXISTS curly_admin_sessions (
    token_hash bytea PRIMARY KEY,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS curly_admin_sessions_expires ON curly_admin_sessions (expires_at);
`

type Accounts struct {
	pool *pgxpool.Pool
}

type CreatedLink struct {
	ID          int64
	ManageToken string
}

type LinkStats struct {
	ID        int64     `json:"id"`
	Alias     string    `json:"alias"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	Clicks    int64     `json:"clicks"`
	Active    bool      `json:"active"`
	Blocked   bool      `json:"blocked"`
	Disabled  bool      `json:"disabled,omitempty"`
}

type Dashboard struct {
	Links   []LinkStats `json:"links"`
	Total   int64       `json:"total"`
	Active  int64       `json:"active"`
	Blocked int64       `json:"blocked,omitempty"`
	Clicks  int64       `json:"clicks"`
	Next    int64       `json:"next"`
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

func randomToken() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (a *Accounts) CreateAdminSession(ctx context.Context) (string, error) {
	token, hash, err := randomToken()
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		_, _ = tx.Exec(ctx, "DELETE FROM curly_admin_sessions WHERE expires_at <= now()")
		_, err := tx.Exec(ctx, `
			INSERT INTO curly_admin_sessions (token_hash, expires_at)
			VALUES ($1, now() + $2::bigint * interval '1 second')
		`, hash, int64(AdminSessionDuration/time.Second))
		return err
	})
	return token, err
}

func (a *Accounts) VerifyAdminSession(ctx context.Context, token string) error {
	if token == "" || len(token) > 256 {
		return ErrSessionMissing
	}
	var exists int
	err := a.pool.QueryRow(ctx, `
		SELECT 1 FROM curly_admin_sessions WHERE token_hash = $1 AND expires_at > now()
	`, hashToken(token)).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrSessionMissing
	}
	return err
}

func (a *Accounts) DeleteAdminSession(ctx context.Context, token string) error {
	if token == "" || len(token) > 256 {
		return nil
	}
	_, err := a.pool.Exec(ctx, "DELETE FROM curly_admin_sessions WHERE token_hash = $1", hashToken(token))
	return err
}

func (a *Accounts) Create(ctx context.Context, alias, target string, expiry time.Duration) (CreatedLink, error) {
	token, tokenHash, err := randomToken()
	if err != nil {
		return CreatedLink{}, err
	}
	var created CreatedLink
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		// Retire expired aliases so they can be reused without deleting moderation history.
		if _, err := tx.Exec(ctx, `
			UPDATE curly_links SET current_alias = false WHERE alias = $1 AND current_alias AND expires_at <= now()
		`, alias); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO curly_links (owner_id, alias, target, expires_at, manage_token_hash)
			VALUES ('', $1, $2, now() + $3::bigint * interval '1 second', $4)
			ON CONFLICT (alias) WHERE current_alias DO NOTHING
			RETURNING id
		`, alias, target, int64(expiry/time.Second), tokenHash).Scan(&created.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAliasTaken
		}
		return err
	})
	if err != nil {
		return CreatedLink{}, err
	}
	created.ManageToken = token
	return created, nil
}

func (a *Accounts) DisableByToken(ctx context.Context, id int64, token string) error {
	if token == "" || len(token) > 256 {
		return ErrLinkMissing
	}
	updated, err := a.pool.Exec(ctx, `
		UPDATE curly_links
		SET disabled_at = now(), current_alias = false
		WHERE id = $1
		  AND manage_token_hash = $2
		  AND current_alias
		  AND NOT blocked
		  AND disabled_at IS NULL
		  AND expires_at > now()
	`, id, hashToken(token))
	if err != nil {
		return err
	}
	if updated.RowsAffected() == 0 {
		return ErrLinkMissing
	}
	return nil
}

func (a *Accounts) Resolve(ctx context.Context, alias string, count bool) (string, error) {
	statement := "SELECT target FROM curly_links WHERE alias = $1 AND current_alias AND NOT blocked AND disabled_at IS NULL AND expires_at > now()"
	if count {
		statement = "UPDATE curly_links SET clicks = clicks + 1 WHERE alias = $1 AND current_alias AND NOT blocked AND disabled_at IS NULL AND expires_at > now() RETURNING target"
	}
	var target string
	err := a.pool.QueryRow(ctx, statement, alias).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLinkMissing
	}
	return target, err
}

func (a *Accounts) ModerationLinks(ctx context.Context, before int64, status, query string) (Dashboard, error) {
	const pageSize = 25
	result := Dashboard{Links: make([]LinkStats, 0, pageSize+1)}
	err := a.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE current_alias AND NOT blocked AND disabled_at IS NULL AND expires_at > now()),
		       count(*) FILTER (WHERE blocked),
		       coalesce(sum(clicks), 0)::bigint
		FROM curly_links
	`).Scan(&result.Total, &result.Active, &result.Blocked, &result.Clicks)
	if err != nil {
		return result, err
	}
	rows, err := a.pool.Query(ctx, `
		SELECT id, alias, target, expires_at, clicks,
		       current_alias AND NOT blocked AND disabled_at IS NULL AND expires_at > now(),
		       blocked, disabled_at IS NOT NULL
		FROM curly_links
		WHERE ($1::bigint = 0 OR id < $1)
		  AND ($2 = '' OR ($2 = 'active' AND current_alias AND NOT blocked AND disabled_at IS NULL AND expires_at > now()) OR ($2 = 'blocked' AND blocked))
		  AND ($3 = '' OR strpos(lower(alias), lower($3)) > 0 OR strpos(lower(target), lower($3)) > 0)
		ORDER BY id DESC LIMIT $4
	`, before, status, query, pageSize+1)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var link LinkStats
		if err := rows.Scan(&link.ID, &link.Alias, &link.URL, &link.ExpiresAt, &link.Clicks, &link.Active, &link.Blocked, &link.Disabled); err != nil {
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
