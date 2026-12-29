// Package fleet implements member-side enrollment, config polling, outbox
// synchronization, heartbeats and backfill for BlackBox Fleet.
package fleet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

// Fingerprint derives a stable identity fingerprint from installation/host ids.
func Fingerprint(installationID, hostID string) string {
	sum := sha256.Sum256([]byte(installationID + "|" + hostID))
	return hex.EncodeToString(sum[:16])
}

// EnrollRequest is the member-side enrollment payload.
type EnrollRequest struct {
	InvitationCode   string `json:"invitation_code"`
	InstallationID   string `json:"installation_id"`
	HostID           string `json:"host_id"`
	Hostname         string `json:"hostname"`
	Name             string `json:"name,omitempty"`
	ProposedGroup    string `json:"proposed_group,omitempty"`
	Fingerprint      string `json:"fingerprint"`
	PollSecretHash   string `json:"poll_secret_hash"`
	CredentialHash   string `json:"credential_hash"`
	CredentialPrefix string `json:"credential_prefix"`
	MemberKind       string `json:"member_kind,omitempty"`
	MemberVersion    string `json:"member_version,omitempty"`
}

// PendingEnrollment is returned by the master on enrollment begin. The member
// must persist Credential and PollSecret with 0600 permissions.
type PendingEnrollment struct {
	EnrollmentID       string `json:"id"`
	VerificationPhrase string `json:"verification_phrase"`
	Status             string `json:"status"`
	PollSecret         string `json:"-"`
	Credential         string `json:"-"`
	MasterURL          string `json:"-"`
}

type enrollResponse struct {
	ID                 string `json:"id"`
	VerificationPhrase string `json:"verification_phrase"`
	Status             string `json:"status"`
	ProtocolVersion    int    `json:"protocol_version"`
}

// Enroll begins a pairing request with a master. It generates fresh poll and
// ingest credentials locally and sends only their hashes to the master.
func Enroll(ctx context.Context, client *http.Client, masterURL, invitationCode, installationID, hostID, hostname, name, group, version, kind string) (PendingEnrollment, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	masterURL = strings.TrimRight(masterURL, "/")
	if masterURL == "" {
		return PendingEnrollment{}, errors.New("master URL required")
	}
	if !strings.HasPrefix(masterURL, "https://") && !isLoopbackURL(masterURL) {
		return PendingEnrollment{}, errors.New("master URL must use HTTPS (plain HTTP allowed only for loopback)")
	}
	if kind == "" {
		kind = "full"
	}
	pollSecret, err := secure.Token(32)
	if err != nil {
		return PendingEnrollment{}, err
	}
	cred, err := secure.Token(32)
	if err != nil {
		return PendingEnrollment{}, err
	}
	if installationID == "" || hostID == "" {
		return PendingEnrollment{}, errors.New("installation and host id required")
	}
	reqBody := EnrollRequest{
		InvitationCode: invitationCode, InstallationID: installationID, HostID: hostID,
		Hostname: hostname, Name: name, ProposedGroup: group,
		Fingerprint: Fingerprint(installationID, hostID), PollSecretHash: secure.HashToken(pollSecret),
		CredentialHash: secure.HashToken(cred), CredentialPrefix: secure.Prefix(cred),
		MemberKind: kind, MemberVersion: version,
	}
	body, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, masterURL+"/api/fleet/v1/enroll", bytes.NewReader(body))
	if err != nil {
		return PendingEnrollment{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", model.ProtocolVersion))
	resp, err := client.Do(req)
	if err != nil {
		return PendingEnrollment{}, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return PendingEnrollment{}, fmt.Errorf("enrollment rejected (status %d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var er enrollResponse
	if err := json.Unmarshal(respBody, &er); err != nil {
		return PendingEnrollment{}, err
	}
	return PendingEnrollment{
		EnrollmentID: er.ID, VerificationPhrase: er.VerificationPhrase, Status: er.Status,
		PollSecret: pollSecret, Credential: cred, MasterURL: masterURL,
	}, nil
}

func isLoopbackURL(u string) bool {
	lower := strings.ToLower(u)
	return strings.HasPrefix(lower, "http://127.0.0.1") || strings.HasPrefix(lower, "http://localhost") || strings.HasPrefix(lower, "http://[::1]")
}

// PollEnrollment queries the master for approval status using the poll
// secret. Returns status (pending, approved, rejected, cancelled).
func PollEnrollment(ctx context.Context, client *http.Client, masterURL, enrollmentID, pollSecret string) (status string, phrase string, err error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(masterURL, "/")+"/api/fleet/v1/enroll/"+enrollmentID, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+pollSecret)
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", model.ProtocolVersion))
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		return "", "", fmt.Errorf("enrollment not found or invalid poll secret (status %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("poll failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var er struct {
		Status             string `json:"status"`
		VerificationPhrase string `json:"verification_phrase"`
	}
	if err := json.Unmarshal(body, &er); err != nil {
		return "", "", err
	}
	return er.Status, er.VerificationPhrase, nil
}

// MemberConfig is returned by the master's config endpoint.
type MemberConfig struct {
	Paused           bool     `json:"paused"`
	Revoked          bool     `json:"revoked"`
	SharedCategories []string `json:"shared_categories"`
	HostID           string   `json:"host_id"`
	MasterTime       int64    `json:"master_time"`
	ProtocolVersion  int      `json:"protocol_version"`
	MasterVersion    string   `json:"master_version,omitempty"`
}

// SyncOptions configures the member synchronization worker.
type SyncOptions struct {
	MasterURL         string
	Credential        string
	HostID            string
	HostName          string
	Version           string
	HTTPClient        *http.Client
	Logger            *slog.Logger
	PollInterval      time.Duration
	HeartbeatInterval time.Duration
	OnConfig          func(ctx context.Context, cfg MemberConfig) error
}

// SyncWorker delivers the immutable fleet outbox to the master, sends
// heartbeats every 15 seconds and polls for updated sharing policy.
type SyncWorker struct {
	st      *store.Store
	opts    SyncOptions
	failures int
}

func NewSyncWorker(st *store.Store, opts SyncOptions) *SyncWorker {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 30 * time.Second
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = 15 * time.Second
	}
	return &SyncWorker{st: st, opts: opts}
}

// Run runs the sync loop until ctx is cancelled.
func (w *SyncWorker) Run(ctx context.Context) error {
	// Immediate config poll + heartbeat.
	_ = w.pollConfig(ctx)
	_ = w.heartbeat(ctx)
	go func() {
		t := time.NewTicker(w.opts.PollInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = w.pollConfig(ctx)
			}
		}
	}()
	go func() {
		t := time.NewTicker(w.opts.HeartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = w.heartbeat(ctx)
			}
		}
	}()
	// Outbox drain loop.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			for {
				done := w.drainOne(ctx)
				if !done {
					break
				}
			}
		}
	}
}

// drainOne sends one due outbox batch. Returns true if another batch may be
// ready immediately.
func (w *SyncWorker) drainOne(ctx context.Context) bool {
	now := time.Now().UTC().UnixMilli()
	row, err := w.st.NextOutbox(ctx, "fleet", now)
	if err != nil {
		return false
	}
	ok, permanent, retryAfter := w.sendBatch(ctx, row)
	if ok {
		if err := w.st.CompleteOutbox(ctx, row.Stream, row.Seq); err != nil {
			w.opts.Logger.Error("complete outbox failed", "error", err)
		}
		w.failures = 0
		return true
	}
	if permanent {
		// A sequence conflict cannot be fixed by retrying the same payload.
		// Keep the row but delay it far into the future so it is visible.
		next := time.Now().Add(6 * time.Hour).UTC().UnixMilli()
		_ = w.st.FailOutbox(ctx, row.Stream, row.Seq, "permanent server rejection", next)
		w.opts.Logger.Error("fleet batch permanently rejected", "seq", row.Seq)
		return true
	}
	w.failures++
	backoff := retryAfter
	if backoff <= 0 {
		base := time.Second << min(w.failures, 8)
		if base > 5*time.Minute {
			base = 5 * time.Minute
		}
		backoff = base + time.Duration(rand.Int63n(int64(base/3)+1))
	}
	next := time.Now().Add(backoff).UTC().UnixMilli()
	_ = w.st.FailOutbox(ctx, row.Stream, row.Seq, "delivery failed", next)
	// Don't spin on other rows while the master is unreachable.
	return false
}

func (w *SyncWorker) sendBatch(ctx context.Context, row *store.OutboxRow) (ok, permanent bool, retryAfter time.Duration) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(w.opts.MasterURL, "/")+"/api/fleet/v1/batches", bytes.NewReader(row.Payload))
	if err != nil {
		return false, true, 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.opts.Credential)
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", model.ProtocolVersion))
	resp, err := w.opts.HTTPClient.Do(req)
	if err != nil {
		return false, false, 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		var ack model.BatchAck
		if err := json.Unmarshal(body, &ack); err != nil {
			return false, false, 0
		}
		return true, false, 0
	case resp.StatusCode == http.StatusConflict:
		w.opts.Logger.Error("fleet sequence conflict", "seq", row.Seq, "body", string(body))
		return false, true, 0
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// Credential revoked or pending: poll config for authoritative state.
		_ = w.pollConfig(ctx)
		return false, false, 10 * time.Second
	case resp.StatusCode == http.StatusTooManyRequests:
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if secs, err := time.ParseDuration(ra + "s"); err == nil {
				return false, false, secs
			}
		}
		return false, false, 30 * time.Second
	case resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusBadRequest:
		w.opts.Logger.Error("fleet batch rejected as invalid", "seq", row.Seq, "body", string(body))
		return false, true, 0
	default:
		return false, false, 0
	}
}

func (w *SyncWorker) pollConfig(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(w.opts.MasterURL, "/")+"/api/fleet/v1/config", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.opts.Credential)
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", model.ProtocolVersion))
	resp, err := w.opts.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("config poll status %d", resp.StatusCode)
	}
	var cfg MemberConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return err
	}
	if w.opts.OnConfig != nil {
		return w.opts.OnConfig(ctx, cfg)
	}
	return nil
}

func (w *SyncWorker) heartbeat(ctx context.Context) error {
	payload := map[string]any{
		"sent_at": time.Now().UTC().UnixMilli(), "version": w.opts.Version, "hostname": w.opts.HostName,
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(w.opts.MasterURL, "/")+"/api/fleet/v1/heartbeat", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.opts.Credential)
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", model.ProtocolVersion))
	resp, err := w.opts.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("heartbeat status %d", resp.StatusCode)
	}
	return nil
}
