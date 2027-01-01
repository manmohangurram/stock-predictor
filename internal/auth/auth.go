// Package auth is the one door into the app: a single admin, a bcrypt password, a short access JWT
// and a rotating refresh token. The signing key is derived from SECRET_KEY, so rotating that secret
// is the emergency lever that ends every session.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

const (
	AccessLifetime = 15 * time.Minute
	RefreshLife    = 30 * 24 * time.Hour
	bcryptCost     = 12
)

var (
	ErrNoAdmin      = errors.New("no admin yet")
	ErrExists       = errors.New("an admin already exists")
	ErrBadPassword  = errors.New("invalid credentials")
	ErrTokenExpired = errors.New("token expired")
	ErrTokenInvalid = errors.New("token invalid")
	ErrTokenReused  = errors.New("refresh token reused")
	ErrShortPass    = errors.New("use at least 10 characters")
	ErrBadUsername  = errors.New("use a name of 1 to 64 characters")
)

type Admin struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	CreatedAt    string `json:"created_at"`
}

type Tokens struct {
	Access         string    `json:"access_token"`
	AccessExpires  time.Time `json:"access_expires_at"`
	Refresh        string    `json:"-"`
	RefreshExpires time.Time `json:"-"`
}

// SigningKey turns the one configured secret into a key dedicated to tokens, so the value that
// encrypts stored secrets is never used directly as a JWT key.
func SigningKey(secret string) []byte {
	sum := sha256.Sum256([]byte("jwt:" + secret))
	return sum[:]
}

func NeedsSetup(pool *sql.DB) (bool, error) {
	n, err := repo.For(pool).Auth.AdminCount()
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

func Current(pool *sql.DB) (*Admin, error) {
	stored, err := repo.For(pool).Auth.CurrentAdmin()
	if err == sql.ErrNoRows {
		return nil, ErrNoAdmin
	}
	if err != nil {
		return nil, err
	}
	return &Admin{
		ID: stored.ID, Username: stored.Username, PasswordHash: stored.PasswordHash,
		CreatedAt: stored.CreatedAt,
	}, nil
}

// Create makes the one admin. The number of admins is checked and enforced by the same statement,
// so two simultaneous setup calls cannot both win.
func Create(pool *sql.DB, username, password string, now time.Time) (*Admin, error) {
	if len(password) < 10 {
		return nil, ErrShortPass
	}
	name := strings.TrimSpace(username)
	if name == "" {
		name = "admin"
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return nil, err
	}
	a := &Admin{ID: ids.New(), Username: name, PasswordHash: string(hash), CreatedAt: tstamp.From(now)}
	created, err := repo.For(pool).Auth.CreateAdmin(repo.Admin{
		ID: a.ID, Username: a.Username, PasswordHash: a.PasswordHash, CreatedAt: a.CreatedAt,
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, ErrExists
	}
	return a, nil
}

// Verify checks the password. It hashes even when the username is wrong, so the answer takes the
// same time either way.
func Verify(pool *sql.DB, username, password string) (*Admin, error) {
	a, err := Current(pool)
	if err == ErrNoAdmin {
		_, _ = bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
		return nil, ErrBadPassword
	}
	if err != nil {
		return nil, err
	}
	if a.Username != strings.TrimSpace(username) {
		_, _ = bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
		return nil, ErrBadPassword
	}
	if bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(password)) != nil {
		return nil, ErrBadPassword
	}
	return a, nil
}

func ChangePassword(pool *sql.DB, current, next string, now time.Time) error {
	a, err := Current(pool)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(current)) != nil {
		return ErrBadPassword
	}
	if len(next) < 10 {
		return ErrShortPass
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcryptCost)
	if err != nil {
		return err
	}
	return repo.For(pool).Auth.SetPassword(a.ID, string(hash), now)
}

// Rename changes the sign-in name. The password is asked for because the name is half the door,
// and this route sits outside the token gate like ChangePassword does.
func Rename(pool *sql.DB, password, username string) (*Admin, error) {
	a, err := Current(pool)
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(password)) != nil {
		return nil, ErrBadPassword
	}
	name := strings.TrimSpace(username)
	if name == "" || len(name) > 64 {
		return nil, ErrBadUsername
	}
	if err := repo.For(pool).Auth.SetUsername(a.ID, name); err != nil {
		return nil, err
	}
	a.Username = name
	return a, nil
}

// Issue mints the pair. Only the refresh token is stored, and only as a hash.
func newTokens(key []byte, adminID, userAgent string, now time.Time) (Tokens, repo.RefreshToken, error) {
	access, err := IssueAccess(key, adminID, now)
	if err != nil {
		return Tokens{}, repo.RefreshToken{}, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Tokens{}, repo.RefreshToken{}, err
	}
	refresh := base64.RawURLEncoding.EncodeToString(raw)
	expires := now.Add(RefreshLife)
	row := repo.RefreshToken{
		ID: ids.New(), AdminID: adminID, TokenHash: hashToken(refresh), CreatedAt: tstamp.From(now),
		ExpiresAt: tstamp.From(expires), UserAgent: userAgent,
	}
	return Tokens{Access: access, AccessExpires: now.Add(AccessLifetime), Refresh: refresh, RefreshExpires: expires}, row, nil
}

func Issue(pool *sql.DB, key []byte, a *Admin, userAgent string, now time.Time) (Tokens, error) {
	tokens, row, err := newTokens(key, a.ID, userAgent, now)
	if err != nil {
		return Tokens{}, err
	}
	if err := repo.For(pool).Auth.InsertRefreshToken(row); err != nil {
		return Tokens{}, err
	}
	return tokens, nil
}

func IssueAccess(key []byte, adminID string, now time.Time) (string, error) {
	claims := jwt.MapClaims{
		"sub": adminID,
		"iat": now.Unix(),
		"exp": now.Add(AccessLifetime).Unix(),
		"jti": ids.New(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

// VerifyAccess returns the admin id, or ErrTokenExpired / ErrTokenInvalid so the client knows
// whether to refresh or to sign in again.
func VerifyAccess(key []byte, token string, now time.Time) (string, error) {
	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, ErrTokenInvalid
		}
		return key, nil
	}, jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return "", ErrTokenExpired
		}
		return "", ErrTokenInvalid
	}
	if !parsed.Valid {
		return "", ErrTokenInvalid
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return "", ErrTokenInvalid
	}
	return sub, nil
}

// Rotate spends the presented refresh token and returns the replacement. A token that has already
// been spent means the cookie was replayed, so every token of that admin is revoked.
func Rotate(pool *sql.DB, key []byte, presented, userAgent string, now time.Time) (*Admin, Tokens, error) {
	a, err := Current(pool)
	if err != nil {
		return nil, Tokens{}, err
	}
	tokens, row, err := newTokens(key, a.ID, userAgent, now)
	if err != nil {
		return nil, Tokens{}, err
	}
	outcome, err := repo.For(pool).Auth.RotateRefresh(hashToken(presented), row, now)
	if err != nil {
		return nil, Tokens{}, err
	}
	switch {
	case !outcome.Found:
		return nil, Tokens{}, ErrTokenInvalid
	case outcome.Reused:
		if _, err := repo.For(pool).Auth.RevokeAll(outcome.AdminID, now); err != nil {
			return nil, Tokens{}, err
		}
		return nil, Tokens{}, ErrTokenReused
	case outcome.Expired:
		return nil, Tokens{}, ErrTokenExpired
	}
	return a, tokens, nil
}

func Revoke(pool *sql.DB, presented string, now time.Time) error {
	return repo.For(pool).Auth.Revoke(hashToken(presented), now)
}

// Session is one live refresh token: a browser that signed in, and when it expires.
type Session struct {
	ID        string
	CreatedAt string
	ExpiresAt string
	UserAgent string
	Current   bool
}

// Sessions lists the refresh tokens still live, the presented one marked as current.
func Sessions(pool *sql.DB, adminID, presented string, now time.Time) ([]Session, error) {
	current := ""
	if presented != "" {
		current = hashToken(presented)
	}
	stored, err := repo.For(pool).Auth.Sessions(adminID, now)
	if err != nil {
		return nil, err
	}
	out := []Session{}
	for _, row := range stored {
		out = append(out, Session{
			ID: row.ID, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt,
			UserAgent: row.UserAgent, Current: current != "" && row.TokenHash == current,
		})
	}
	return out, nil
}

// RevokeAllCount ends every live session and says how many it ended.
func RevokeAllCount(pool *sql.DB, adminID string, now time.Time) (int64, error) {
	return repo.For(pool).Auth.RevokeAll(adminID, now)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
