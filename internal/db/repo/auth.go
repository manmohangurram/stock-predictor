package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type Admin struct {
	ID           string
	Username     string
	PasswordHash string
	CreatedAt    string
}

type RefreshToken struct {
	ID        string
	AdminID   string
	TokenHash string
	CreatedAt string
	ExpiresAt string
	UserAgent string
	Revoked   bool
}

type Session struct {
	ID        string
	TokenHash string
	CreatedAt string
	ExpiresAt string
	UserAgent string
}

type Auth struct{ db *sql.DB }

func NewAuth(db *sql.DB) *Auth { return &Auth{db: db} }

func (a *Auth) AdminCount() (int, error) {
	var n int
	err := a.db.QueryRow("SELECT COUNT(*) FROM admin").Scan(&n)
	return n, err
}

func (a *Auth) CurrentAdmin() (Admin, error) {
	var adm Admin
	err := a.db.QueryRow("SELECT id, username, password_hash, created_at FROM admin LIMIT 1").
		Scan(&adm.ID, &adm.Username, &adm.PasswordHash, &adm.CreatedAt)
	return adm, err
}

// CreateAdmin inserts the admin and adopts orphan keys; the count check shares the transaction.
func (a *Auth) CreateAdmin(adm Admin) (bool, error) {
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow("SELECT COUNT(*) FROM admin").Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if _, err := tx.Exec("INSERT INTO admin (id, username, password_hash, created_at) VALUES (?, ?, ?, ?)",
		adm.ID, adm.Username, adm.PasswordHash, adm.CreatedAt); err != nil {
		return false, err
	}
	if _, err := tx.Exec("UPDATE api_keys SET user_id = ? WHERE user_id IS NULL", adm.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (a *Auth) SetPassword(adminID, hash string, now time.Time) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE admin SET password_hash = ? WHERE id = ?", hash, adminID); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE refresh_tokens SET revoked_at = ? WHERE admin_id = ? AND revoked_at IS NULL",
		tstamp.From(now), adminID); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *Auth) SetUsername(adminID, name string) error {
	_, err := a.db.Exec("UPDATE admin SET username = ? WHERE id = ?", name, adminID)
	return err
}

func (a *Auth) InsertRefreshToken(t RefreshToken) error {
	_, err := a.db.Exec(
		`INSERT INTO refresh_tokens (id, admin_id, token_hash, created_at, expires_at, user_agent)
         VALUES (?, ?, ?, ?, ?, ?)`,
		t.ID, t.AdminID, t.TokenHash, t.CreatedAt, t.ExpiresAt, t.UserAgent)
	return err
}

type RotateOutcome struct {
	AdminID string
	Found   bool
	Reused  bool
	Expired bool
}

func (a *Auth) RotateRefresh(oldHash string, replacement RefreshToken, now time.Time) (RotateOutcome, error) {
	tx, err := a.db.Begin()
	if err != nil {
		return RotateOutcome{}, err
	}
	defer tx.Rollback()
	var stored RefreshToken
	var revoked sql.NullString
	err = tx.QueryRow(
		"SELECT id, admin_id, expires_at, revoked_at FROM refresh_tokens WHERE token_hash = ?", oldHash).
		Scan(&stored.ID, &stored.AdminID, &stored.ExpiresAt, &revoked)
	if err == sql.ErrNoRows {
		return RotateOutcome{}, nil
	}
	if err != nil {
		return RotateOutcome{}, err
	}
	if revoked.Valid {
		return RotateOutcome{AdminID: stored.AdminID, Found: true, Reused: true}, nil
	}
	if until, perr := time.Parse(time.RFC3339, stored.ExpiresAt); perr == nil && !now.Before(until) {
		return RotateOutcome{AdminID: stored.AdminID, Found: true, Expired: true}, nil
	}
	res, err := tx.Exec(
		"UPDATE refresh_tokens SET revoked_at = ?, replaced_by = ? WHERE id = ? AND revoked_at IS NULL",
		tstamp.From(now), replacement.ID, stored.ID)
	if err != nil {
		return RotateOutcome{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return RotateOutcome{}, err
	}
	if n == 0 {
		return RotateOutcome{AdminID: stored.AdminID, Found: true, Reused: true}, nil
	}
	if _, err := tx.Exec(
		`INSERT INTO refresh_tokens (id, admin_id, token_hash, created_at, expires_at, user_agent)
         VALUES (?, ?, ?, ?, ?, ?)`,
		replacement.ID, replacement.AdminID, replacement.TokenHash, replacement.CreatedAt,
		replacement.ExpiresAt, replacement.UserAgent); err != nil {
		return RotateOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return RotateOutcome{}, err
	}
	return RotateOutcome{AdminID: stored.AdminID, Found: true}, nil
}

func (a *Auth) Revoke(hash string, now time.Time) error {
	_, err := a.db.Exec("UPDATE refresh_tokens SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL",
		tstamp.From(now), hash)
	return err
}

func (a *Auth) RevokeAll(adminID string, now time.Time) (int64, error) {
	res, err := a.db.Exec("UPDATE refresh_tokens SET revoked_at = ? WHERE admin_id = ? AND revoked_at IS NULL",
		tstamp.From(now), adminID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (a *Auth) Sessions(adminID string, now time.Time) ([]Session, error) {
	rows, err := a.db.Query(
		`SELECT id, token_hash, created_at, expires_at, COALESCE(user_agent, '')
           FROM refresh_tokens
          WHERE admin_id = ? AND revoked_at IS NULL AND expires_at > ?
          ORDER BY created_at DESC LIMIT 50`, adminID, tstamp.From(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.TokenHash, &s.CreatedAt, &s.ExpiresAt, &s.UserAgent); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
