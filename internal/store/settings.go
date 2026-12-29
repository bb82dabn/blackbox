package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Setting keys used across the application.
const (
	SetInstallationName   = "installation_name"
	SetRetentionOverrides = "retention_overrides"
	SetStorageCeilingGB   = "storage_ceiling_gb"
	SetFleetMode          = "fleet_mode" // standalone | master | member
	SetMasterURL          = "fleet_master_url"
	SetMasterCredential   = "fleet_master_credential" // encrypted at rest
	SetMemberCredHash     = "fleet_member_credential_hash"
	SetMemberInstallation = "fleet_member_installation_id"
	SetSharedCategories   = "fleet_shared_categories"
	SetSharingPaused      = "fleet_sharing_paused"
	SetRecordingMode      = "recording_mode" // local | remote | both
	SetSetupComplete      = "setup_complete"
	SetRetentionPreview   = "retention_preview"
	SetRetentionPolicy    = "retention_policy"
	SetStaleAfterSec      = "stale_after_sec"
	SetUnreachableAfterSec = "unreachable_after_sec"
	SetNotificationRoute  = "notification_route" // local | master | both
	SetRedactionExtra     = "redaction_extra_rules"
	SetServiceInternal    = "internal"
)

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.rdb.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

func (s *Store) GetSettingDefault(ctx context.Context, key, def string) string {
	v, err := s.GetSetting(ctx, key)
	if err != nil || strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, now)
		return err
	})
}

func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
		return err
	})
}

// AllSettings returns all non-sensitive settings for the settings API.
func (s *Store) AllSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if k == SetMasterCredential || k == SetMemberCredHash {
			continue
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) GetJSONSetting(ctx context.Context, key string, dst any) error {
	v, err := s.GetSetting(ctx, key)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(v), dst)
}

func (s *Store) SetJSONSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, key, string(b))
}

func (s *Store) GetState(ctx context.Context, key string) (string, error) {
	var v string
	err := s.rdb.QueryRowContext(ctx, `SELECT value FROM app_state WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

func (s *Store) SetState(ctx context.Context, key, value string) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO app_state(key, value, updated_at) VALUES(?,?,?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, now)
		return err
	})
}

func (s *Store) DeleteState(ctx context.Context, key string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM app_state WHERE key = ?`, key)
		return err
	})
}

func (s *Store) IsSetupComplete(ctx context.Context) bool {
	v, err := s.GetSetting(ctx, SetSetupComplete)
	return err == nil && v == "true"
}

func (s *Store) FleetMode(ctx context.Context) string {
	m := s.GetSettingDefault(ctx, SetFleetMode, "standalone")
	if m != "master" && m != "member" {
		return "standalone"
	}
	return m
}

// GetIntSetting reads an integer setting with a default.
func (s *Store) GetIntSetting(ctx context.Context, key string, def int) int {
	v, err := s.GetSetting(ctx, key)
	if err != nil {
		return def
	}
	var n int
	for _, c := range strings.TrimSpace(v) {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	return n
}
