package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// OAuthClient is a dynamically registered client. SecretHash is nil for a public client.
type OAuthClient struct {
	ID         string
	Name       string
	SecretHash []byte
	Redirects  []string
	CreatedAt  time.Time
	RevokedAt  *time.Time
}

// PendingAuth is an in-progress authorization request waiting for the operator.
type PendingAuth struct {
	ID          string
	ClientID    string
	RedirectURI string
	Challenge   string
	Resource    string
	Scope       string
	State       string
}

// IssuedGrant is a new access token and refresh token. The raw values are not stored.
type IssuedGrant struct {
	Access    string
	Refresh   string
	ExpiresIn int
	AccessID  string
}

// CreateApproval issues a one-time code the operator types on the consent page.
func (s *Store) CreateApproval(ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = oauth.ApprovalTTL
	}
	display, sum, err := auth.NewEnrollmentCode()
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(
		`INSERT INTO oauth_approvals (id, code_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		NewID("apv_"), sum, nowMS(), time.Now().Add(ttl).UnixMilli(),
	)
	if err != nil {
		return "", err
	}
	return display, nil
}

// ConsumeApproval accepts a code once. A bad, used, or expired code returns ErrUnauthorized.
func (s *Store) ConsumeApproval(code string) error {
	sum := auth.HashSecret(auth.NormalizeCode(code))
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	var hash []byte
	var expires int64
	var used sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, code_hash, expires_at, used_at FROM oauth_approvals WHERE code_hash = ?`, sum,
	).Scan(&id, &hash, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if !auth.SecretEqual(hash, sum) {
		return ErrUnauthorized
	}
	if used.Valid || time.Now().After(time.UnixMilli(expires)) {
		return ErrUnauthorized
	}
	if _, err := tx.Exec(`UPDATE oauth_approvals SET used_at = ? WHERE id = ?`, nowMS(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateOAuthClient stores a client. secretHash nil means a public client.
func (s *Store) CreateOAuthClient(name string, redirects []string, secretHash []byte) (OAuthClient, error) {
	if strings.TrimSpace(name) == "" {
		name = "mcp-client"
	}
	if len(name) > 128 {
		name = name[:128]
	}
	body, err := json.Marshal(redirects)
	if err != nil {
		return OAuthClient{}, err
	}
	c := OAuthClient{
		ID:         NewID("ocl_"),
		Name:       name,
		SecretHash: secretHash,
		Redirects:  redirects,
		CreatedAt:  time.Now(),
	}
	_, err = s.db.Exec(
		`INSERT INTO oauth_clients (id, name, secret_hash, redirect_uris, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, c.Name, secretHash, string(body), c.CreatedAt.UnixMilli(),
	)
	if err != nil {
		return OAuthClient{}, err
	}
	return c, nil
}

// GetOAuthClient loads a client, including a revoked one.
func (s *Store) GetOAuthClient(id string) (OAuthClient, error) {
	row := s.db.QueryRow(
		`SELECT id, name, secret_hash, redirect_uris, created_at, revoked_at FROM oauth_clients WHERE id = ?`, id,
	)
	c, err := scanClient(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClient{}, ErrNotFound
	}
	return c, err
}

// ListOAuthClients returns clients without secret hashes.
func (s *Store) ListOAuthClients() ([]OAuthClient, error) {
	rows, err := s.db.Query(`SELECT id, name, secret_hash, redirect_uris, created_at, revoked_at FROM oauth_clients ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OAuthClient
	for rows.Next() {
		c, err := scanClient(rows.Scan)
		if err != nil {
			return nil, err
		}
		c.SecretHash = nil
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanClient(scan func(dest ...any) error) (OAuthClient, error) {
	var c OAuthClient
	var redirects string
	var secret []byte
	var created int64
	var revoked sql.NullInt64
	if err := scan(&c.ID, &c.Name, &secret, &redirects, &created, &revoked); err != nil {
		return OAuthClient{}, err
	}
	if len(secret) > 0 {
		c.SecretHash = secret
	}
	if err := json.Unmarshal([]byte(redirects), &c.Redirects); err != nil {
		return OAuthClient{}, err
	}
	c.CreatedAt = time.UnixMilli(created)
	c.RevokedAt = timePtr(revoked)
	return c, nil
}

// RevokeOAuthClient revokes the client and every grant it issued.
func (s *Store) RevokeOAuthClient(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE oauth_clients SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, nowMS(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	now := nowMS()
	if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE client_id = ? AND revoked_at IS NULL`, now, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE oauth_refresh SET revoked_at = ? WHERE client_id = ? AND revoked_at IS NULL`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SavePending stores an authorization request until the operator approves it.
func (s *Store) SavePending(p PendingAuth, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = oauth.PendingTTL
	}
	now := time.Now()
	_, err := s.db.Exec(
		`INSERT INTO oauth_pending (id, client_id, redirect_uri, code_challenge, resource, scope, state, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.ClientID, p.RedirectURI, p.Challenge, p.Resource, p.Scope, p.State,
		now.UnixMilli(), now.Add(ttl).UnixMilli(),
	)
	return err
}

// GetPending loads a request that has not expired.
func (s *Store) GetPending(id string) (PendingAuth, error) {
	var p PendingAuth
	var expires int64
	err := s.db.QueryRow(
		`SELECT id, client_id, redirect_uri, code_challenge, resource, scope, state, expires_at FROM oauth_pending WHERE id = ?`,
		id,
	).Scan(&p.ID, &p.ClientID, &p.RedirectURI, &p.Challenge, &p.Resource, &p.Scope, &p.State, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return PendingAuth{}, ErrNotFound
	}
	if err != nil {
		return PendingAuth{}, err
	}
	if time.Now().After(time.UnixMilli(expires)) {
		_, _ = s.db.Exec(`DELETE FROM oauth_pending WHERE id = ?`, id)
		return PendingAuth{}, ErrNotFound
	}
	return p, nil
}

// DeletePending removes a request after it has been approved or abandoned.
func (s *Store) DeletePending(id string) error {
	res, err := s.db.Exec(`DELETE FROM oauth_pending WHERE id = ? AND expires_at > ?`, id, nowMS())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// CreateAuthCode stores a hashed authorization code bound to the PKCE challenge.
func (s *Store) CreateAuthCode(clientID, redirectURI, challenge, resource, scope, capsJSON string, machines []string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = oauth.CodeTTL
	}
	raw, sum, err := auth.NewSecret("fac_")
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(machines)
	if err != nil {
		return "", err
	}
	now := time.Now()
	_, err = s.db.Exec(
		`INSERT INTO oauth_codes (id, code_hash, client_id, redirect_uri, code_challenge, resource, machines, scope, capabilities, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("cod_"), sum, clientID, redirectURI, challenge, resource, string(body), scope, capsJSON,
		now.UnixMilli(), now.Add(ttl).UnixMilli(),
	)
	if err != nil {
		return "", err
	}
	return raw, nil
}

// ConsumeAuthCode checks PKCE, burns the code, and returns the approved machines.
// A mismatch still burns a code that was found, so a verifier cannot be retried.
func (s *Store) ConsumeAuthCode(raw, clientID, redirectURI, verifier, resource string) (machines []string, scope, capsJSON string, err error) {
	sum := auth.HashSecret(raw)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", "", err
	}
	defer tx.Rollback()
	var id, boundClient, redirect, challenge, storedResource, machinesJSON, storedScope, storedCaps string
	var hash []byte
	var expires int64
	var used sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, code_hash, client_id, redirect_uri, code_challenge, resource, machines, scope, capabilities, expires_at, used_at
		 FROM oauth_codes WHERE code_hash = ?`, sum,
	).Scan(&id, &hash, &boundClient, &redirect, &challenge, &storedResource, &machinesJSON, &storedScope, &storedCaps, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", ErrInvalidGrant
	}
	if err != nil {
		return nil, "", "", err
	}
	if !auth.SecretEqual(hash, sum) {
		return nil, "", "", ErrInvalidGrant
	}
	if !used.Valid {
		if _, err := tx.Exec(`UPDATE oauth_codes SET used_at = ? WHERE id = ?`, nowMS(), id); err != nil {
			return nil, "", "", err
		}
	}
	fail := used.Valid || time.Now().After(time.UnixMilli(expires)) ||
		boundClient != clientID || redirect != redirectURI ||
		!oauth.VerifyS256(verifier, challenge) ||
		!oauthex.MatchesResource([]string{storedResource}, resource)
	if fail {
		if err := tx.Commit(); err != nil {
			return nil, "", "", err
		}
		return nil, "", "", ErrInvalidGrant
	}
	if err := json.Unmarshal([]byte(machinesJSON), &machines); err != nil {
		return nil, "", "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", "", err
	}
	return machines, storedScope, storedCaps, nil
}

// IssueGrant inserts an access token and a refresh token in one family.
// family empty starts a new family.
func (s *Store) IssueGrant(clientID string, machines []string, resource, scope, capsJSON, family string, accessTTL, refreshTTL time.Duration) (IssuedGrant, error) {
	if accessTTL <= 0 {
		accessTTL = oauth.AccessTTL
	}
	if refreshTTL <= 0 {
		refreshTTL = oauth.RefreshTTL
	}
	if family == "" {
		family = NewID("fam_")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return IssuedGrant{}, err
	}
	defer tx.Rollback()
	issued, err := insertGrant(tx, clientID, machines, resource, scope, capsJSON, family, accessTTL, refreshTTL)
	if err != nil {
		return IssuedGrant{}, err
	}
	if err := tx.Commit(); err != nil {
		return IssuedGrant{}, err
	}
	return issued, nil
}

func insertGrant(tx *sql.Tx, clientID string, machines []string, resource, scope, capsJSON, family string, accessTTL, refreshTTL time.Duration) (IssuedGrant, error) {
	access, accessHash, err := auth.NewSecret("flt_")
	if err != nil {
		return IssuedGrant{}, err
	}
	refresh, refreshHash, err := auth.NewSecret("frt_")
	if err != nil {
		return IssuedGrant{}, err
	}
	body, err := json.Marshal(machines)
	if err != nil {
		return IssuedGrant{}, err
	}
	now := time.Now()
	accessID := NewID("tok_")
	_, err = tx.Exec(
		`INSERT INTO tokens (id, name, token_hash, machines, created_at, expires_at, resource, client_id, capabilities)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		accessID, "oa_"+accessID, accessHash, string(body), now.UnixMilli(), now.Add(accessTTL).UnixMilli(), resource, clientID, capsJSON,
	)
	if err != nil {
		return IssuedGrant{}, err
	}
	_, err = tx.Exec(
		`INSERT INTO oauth_refresh (id, token_hash, client_id, access_token_id, machines, resource, scope, capabilities, family_id, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		NewID("rfr_"), refreshHash, clientID, accessID, string(body), resource, scope, capsJSON, family,
		now.UnixMilli(), now.Add(refreshTTL).UnixMilli(),
	)
	if err != nil {
		return IssuedGrant{}, err
	}
	return IssuedGrant{Access: access, Refresh: refresh, ExpiresIn: int(accessTTL.Seconds()), AccessID: accessID}, nil
}

// RotateGrant exchanges a refresh token for a new pair.
// Presenting a refresh token that was already used revokes the family.
func (s *Store) RotateGrant(raw, clientID, resource string, accessTTL, refreshTTL time.Duration) (IssuedGrant, error) {
	sum := auth.HashSecret(raw)
	tx, err := s.db.Begin()
	if err != nil {
		return IssuedGrant{}, err
	}
	defer tx.Rollback()
	var id, boundClient, accessID, machinesJSON, storedResource, scope, capsJSON, family string
	var hash []byte
	var expires int64
	var used, revoked sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, token_hash, client_id, access_token_id, machines, resource, scope, capabilities, family_id, expires_at, used_at, revoked_at
		 FROM oauth_refresh WHERE token_hash = ?`, sum,
	).Scan(&id, &hash, &boundClient, &accessID, &machinesJSON, &storedResource, &scope, &capsJSON, &family, &expires, &used, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return IssuedGrant{}, ErrInvalidGrant
	}
	if err != nil {
		return IssuedGrant{}, err
	}
	if !auth.SecretEqual(hash, sum) {
		return IssuedGrant{}, ErrInvalidGrant
	}
	if used.Valid {
		if err := revokeFamily(tx, family); err != nil {
			return IssuedGrant{}, err
		}
		if err := tx.Commit(); err != nil {
			return IssuedGrant{}, err
		}
		return IssuedGrant{}, ErrReused
	}
	if revoked.Valid || time.Now().After(time.UnixMilli(expires)) || boundClient != clientID ||
		!oauthex.MatchesResource([]string{storedResource}, resource) {
		return IssuedGrant{}, ErrInvalidGrant
	}
	if _, err := tx.Exec(`UPDATE oauth_refresh SET used_at = ? WHERE id = ?`, nowMS(), id); err != nil {
		return IssuedGrant{}, err
	}
	if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, nowMS(), accessID); err != nil {
		return IssuedGrant{}, err
	}
	var machines []string
	if err := json.Unmarshal([]byte(machinesJSON), &machines); err != nil {
		return IssuedGrant{}, err
	}
	issued, err := insertGrant(tx, clientID, machines, storedResource, scope, capsJSON, family, accessTTL, refreshTTL)
	if err != nil {
		return IssuedGrant{}, err
	}
	if err := tx.Commit(); err != nil {
		return IssuedGrant{}, err
	}
	return issued, nil
}

func revokeFamily(tx *sql.Tx, family string) error {
	now := nowMS()
	if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE revoked_at IS NULL AND id IN (SELECT access_token_id FROM oauth_refresh WHERE family_id = ?)`, now, family); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE oauth_refresh SET revoked_at = ? WHERE family_id = ? AND revoked_at IS NULL`, now, family)
	return err
}

// RevokeRawOAuthToken revokes an access token or a refresh-token family.
// An unknown token is not an error, so this endpoint is not an oracle.
func (s *Store) RevokeRawOAuthToken(raw string) error {
	sum := auth.HashSecret(raw)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMS()
	res, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE token_hash = ? AND client_id != '' AND revoked_at IS NULL`, now, sum)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err := tx.Exec(`UPDATE oauth_refresh SET revoked_at = ? WHERE access_token_id IN (SELECT id FROM tokens WHERE token_hash = ?) AND revoked_at IS NULL`, now, sum); err != nil {
			return err
		}
		return tx.Commit()
	}
	var family string
	err = tx.QueryRow(`SELECT family_id FROM oauth_refresh WHERE token_hash = ?`, sum).Scan(&family)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if err := revokeFamily(tx, family); err != nil {
		return err
	}
	return tx.Commit()
}

// ApprovedClients includes a client with an expired access token if it
// can still refresh. Registration alone never counts as permission to read.
func (s *Store) ApprovedClients() (map[string]bool, error) {
	now := nowMS()
	rows, err := s.db.Query(`
		SELECT client_id FROM tokens WHERE client_id != '' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)
		UNION
		SELECT client_id FROM oauth_refresh WHERE revoked_at IS NULL AND used_at IS NULL AND expires_at > ?
	`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	clients := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		clients[id] = true
	}
	return clients, rows.Err()
}

// ListGrants returns OAuth access tokens (those with a client id).
func (s *Store) ListGrants() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, name, machines, created_at, revoked_at, last_used_at, expires_at, resource, client_id, capabilities FROM tokens WHERE client_id != '' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		tok, err := scanToken(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

// RevokeGrant revokes one OAuth access token and the refresh family that issued it.
func (s *Store) RevokeGrant(accessID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var clientID string
	err = tx.QueryRow(`SELECT client_id FROM tokens WHERE id = ? AND client_id != ''`, accessID).Scan(&clientID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var family string
	err = tx.QueryRow(`SELECT family_id FROM oauth_refresh WHERE access_token_id = ?`, accessID).Scan(&family)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if family != "" {
		if err := revokeFamily(tx, family); err != nil {
			return err
		}
	} else if _, err := tx.Exec(`UPDATE tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, nowMS(), accessID); err != nil {
		return err
	}
	return tx.Commit()
}
