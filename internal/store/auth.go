package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// UserRecord includes credential material; never serialize directly.
type UserRecord struct {
	model.User
	PasswordHash string
	TOTPSecret   string // encrypted at rest
	TOTPLastStep int64
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, u model.User, passwordHash string) (model.User, error) {
	u.Username = strings.ToLower(strings.TrimSpace(u.Username))
	if u.Username == "" || passwordHash == "" {
		return u, fmt.Errorf("%w: username and password required", ErrValidation)
	}
	if u.Role == "" {
		u.Role = "viewer"
	}
	if u.Role != "admin" && u.Role != "operator" && u.Role != "viewer" {
		return u, fmt.Errorf("%w: invalid role", ErrValidation)
	}
	now := s.NowMS()
	if u.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return u, err
		}
		u.ID = id
	}
	if u.DisplayName == "" {
		u.DisplayName = u.Username
	}
	u.CreatedAt, u.UpdatedAt = now, now
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO users(id, username, display_name, password_hash, role, disabled, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?)`, u.ID, u.Username, u.DisplayName, passwordHash, u.Role, 0, now, now)
		return err
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return u, ErrConflict
		}
		return u, err
	}
	return u, nil
}

func (s *Store) GetUser(ctx context.Context, id string) (UserRecord, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT id, username, display_name, role, disabled, totp_enabled, created_at, updated_at, last_login_at,
 password_hash, totp_secret, totp_last_step FROM users WHERE id = ?`, id)
	return s.scanUserRecord(row)
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (UserRecord, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT id, username, display_name, role, disabled, totp_enabled, created_at, updated_at, last_login_at,
 password_hash, totp_secret, totp_last_step FROM users WHERE username = ? COLLATE NOCASE`, strings.TrimSpace(username))
	return s.scanUserRecord(row)
}

func (s *Store) scanUserRecord(r rowScanner) (UserRecord, error) {
	var u UserRecord
	var disabled, totpEnabled int
	err := r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &disabled, &totpEnabled, &u.CreatedAt, &u.UpdatedAt,
		&u.LastLoginAt, &u.PasswordHash, &u.TOTPSecret, &u.TOTPLastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, err
	}
	u.Disabled = disabled != 0
	u.TOTPEnabled = totpEnabled != 0
	hosts, _ := s.userScopes(context.Background(), u.ID)
	u.Hosts, u.Groups = hosts.hosts, hosts.groups
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]model.User, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, username, display_name, role, disabled, totp_enabled, created_at, updated_at, last_login_at FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		var u model.User
		var disabled, totp int
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &disabled, &totp, &u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt); err != nil {
			return nil, err
		}
		u.Disabled = disabled != 0
		u.TOTPEnabled = totp != 0
		sc, _ := s.userScopes(ctx, u.ID)
		u.Hosts, u.Groups = sc.hosts, sc.groups
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUser(ctx context.Context, id string, displayName, role *string, disabled *bool) (model.User, error) {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if role != nil {
			if *role != "admin" && *role != "operator" && *role != "viewer" {
				return fmt.Errorf("%w: invalid role", ErrValidation)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE users SET role=?, updated_at=? WHERE id=?`, *role, s.NowMS(), id); err != nil {
				return err
			}
		}
		if displayName != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name=?, updated_at=? WHERE id=?`, *displayName, s.NowMS(), id); err != nil {
				return err
			}
		}
		if disabled != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled=?, updated_at=? WHERE id=?`, boolInt(*disabled), s.NowMS(), id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.User{}, err
	}
	rec, err := s.GetUser(ctx, id)
	if err != nil {
		return model.User{}, err
	}
	return rec.User, nil
}

func (s *Store) UpdateUserPassword(ctx context.Context, id, passwordHash string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=?, updated_at=? WHERE id=?`, passwordHash, s.NowMS(), id)
		return err
	})
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var admins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role='admin' AND disabled=0 AND id != ?`, id).Scan(&admins); err != nil {
			return err
		}
		var role string
		err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id=?`, id).Scan(&role)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if role == "admin" && admins == 0 {
			return fmt.Errorf("%w: cannot delete the last administrator", ErrValidation)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_host_scopes WHERE user_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_group_scopes WHERE user_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id=?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)
		return err
	})
}

// SessionRecord is a resolved session with its user.
type SessionRecord struct {
	ID        string // hash of cookie token
	UserID    string
	CSRFToken string // hash of csrf token
	CreatedAt int64
	ExpiresAt int64
	LastSeen  int64
	IP        string
	UserAgent string
	User      model.User
}

func (s *Store) CreateSession(ctx context.Context, idHash, userID, csrfHash, ip, ua string, ttlMS int64) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions(id, user_id, csrf_token, created_at, expires_at, last_seen_at, ip, user_agent)
VALUES (?,?,?,?,?,?,?,?)`, idHash, userID, csrfHash, now, now+ttlMS, now, ip, ua)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, now, userID)
		return err
	})
}

func (s *Store) GetSession(ctx context.Context, idHash string) (SessionRecord, error) {
	var sr SessionRecord
	var disabled, totpEnabled int
	err := s.rdb.QueryRowContext(ctx, `SELECT s.id, s.user_id, s.csrf_token, s.created_at, s.expires_at, s.last_seen_at, s.ip, s.user_agent,
 u.id, u.username, u.display_name, u.role, u.disabled, u.totp_enabled, u.created_at, u.updated_at, u.last_login_at
FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, idHash).Scan(
		&sr.ID, &sr.UserID, &sr.CSRFToken, &sr.CreatedAt, &sr.ExpiresAt, &sr.LastSeen, &sr.IP, &sr.UserAgent,
		&sr.User.ID, &sr.User.Username, &sr.User.DisplayName, &sr.User.Role, &disabled, &totpEnabled,
		&sr.User.CreatedAt, &sr.User.UpdatedAt, &sr.User.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sr, ErrNotFound
	}
	if err != nil {
		return sr, err
	}
	sr.User.Disabled = disabled != 0
	sr.User.TOTPEnabled = totpEnabled != 0
	if sr.User.Disabled || sr.ExpiresAt <= s.NowMS() {
		return sr, ErrNotFound
	}
	sc, _ := s.userScopes(ctx, sr.User.ID)
	sr.User.Hosts, sr.User.Groups = sc.hosts, sc.groups
	return sr, nil
}

func (s *Store) TouchSession(ctx context.Context, idHash string, now int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ? AND last_seen_at < ?`, now, idHash, now-60000)
		return err
	})
}

func (s *Store) DeleteSession(ctx context.Context, idHash string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, idHash)
		return err
	})
}

func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	})
}

func (s *Store) PruneExpiredSessions(ctx context.Context) (int64, error) {
	var n int64
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.NowMS())
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return n, err
}

// TOTP management.
func (s *Store) SetTOTP(ctx context.Context, userID, encryptedSecret string, enabled bool, lastStep int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret=?, totp_enabled=?, totp_last_step=?, updated_at=? WHERE id=?`,
			encryptedSecret, boolInt(enabled), lastStep, s.NowMS(), userID)
		return err
	})
}

func (s *Store) SetRecoveryCodes(ctx context.Context, userID string, codeHashes []string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, h := range codeHashes {
			if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes(user_id, code_hash) VALUES (?,?)`, userID, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// ConsumeRecoveryCode marks a matching recovery code used.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	used := false
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
			s.NowMS(), userID, codeHash)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		used = n > 0
		return nil
	})
	return used, err
}

func (s *Store) RemainingRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// User scopes.
type userScopes struct {
	hosts  []string
	groups []string
}

func (s *Store) userScopes(ctx context.Context, userID string) (userScopes, error) {
	var out userScopes
	rows, err := s.rdb.QueryContext(ctx, `SELECT host_id FROM user_host_scopes WHERE user_id = ?`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return out, err
		}
		out.hosts = append(out.hosts, h)
	}
	rows.Close()
	rows, err = s.rdb.QueryContext(ctx, `SELECT group_name FROM user_group_scopes WHERE user_id = ?`, userID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			rows.Close()
			return out, err
		}
		out.groups = append(out.groups, g)
	}
	rows.Close()
	return out, rows.Err()
}

func (s *Store) SetUserScopes(ctx context.Context, userID string, hosts, groups []string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_host_scopes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, h := range hosts {
			if h == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_host_scopes(user_id, host_id) VALUES (?,?)`, userID, h); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_group_scopes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, g := range groups {
			if g == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_group_scopes(user_id, group_name) VALUES (?,?)`, userID, g); err != nil {
				return err
			}
		}
		return nil
	})
}

// Audit logging.
func (s *Store) AddAudit(ctx context.Context, actor, action, target, detail, ip string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(ts, actor, action, target, detail, ip) VALUES (?,?,?,?,?,?)`,
			s.NowMS(), actor, action, target, detail, ip)
		return err
	})
}

type AuditEntry struct {
	ID     int64  `json:"id"`
	TS     int64  `json:"ts"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	IP     string `json:"ip"`
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, ts, actor, action, target, detail, ip FROM audit_log ORDER BY ts DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
