// Command blackbox-recorder is the lightweight native Linux collector. It
// buffers observations in a bounded persistent SQLite queue and delivers them
// to a BlackBox core, either with a recorder token or via BlackBox Fleet
// enrollment as a recorder-only source.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/recorder"
	"github.com/bb82dabn/blackbox/internal/secure"
)

const version = "0.1.0-beta.1"

type identity struct {
	InstallationID string `json:"installation_id"`
	HostID         string `json:"host_id"`
	Hostname       string `json:"hostname"`
	Mode           string `json:"mode"` // recorder (static token) or fleet (enrolled recorder-only)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func loadOrCreateIdentity(dir string) (identity, error) {
	path := filepath.Join(dir, "identity.json")
	if b, err := os.ReadFile(path); err == nil {
		var id identity
		if json.Unmarshal(b, &id) == nil && id.InstallationID != "" && id.HostID != "" {
			return id, nil
		}
	}
	inst, err := secure.HexToken(16)
	if err != nil {
		return identity{}, err
	}
	hostID, err := secure.HexToken(12)
	if err != nil {
		return identity{}, err
	}
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "linux-host"
	}
	id := identity{InstallationID: inst, HostID: hostID, Hostname: hostname, Mode: "recorder"}
	if err := saveIdentity(dir, id); err != nil {
		return identity{}, err
	}
	return id, nil
}

func saveIdentity(dir string, id identity) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(id, "", "  ")
	path := filepath.Join(dir, "identity.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func readToken(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "recorder.token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeToken(dir, tok string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, "recorder.token")
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func run() error {
	fs := flag.NewFlagSet("blackbox-recorder", flag.ExitOnError)
	master := fs.String("master", envFirst("BLACKBOX_MASTER_URL", "BLACKBOX_SERVER_URL"), "BlackBox core URL (http:// for loopback or https:// for remote)")
	tokenFlag := fs.String("token", envFirst("BLACKBOX_RECORDER_TOKEN"), "recorder bearer token (or read from data-dir/recorder.token)")
	invite := fs.String("invite", envFirst("BLACKBOX_INVITATION_CODE"), "fleet invitation code to enroll as a recorder-only source")
	name := fs.String("name", envFirst("BLACKBOX_RECORDER_NAME"), "display name proposed during enrollment (defaults to hostname)")
	dataDir := fs.String("data-dir", envFirstDefault("BLACKBOX_RECORDER_DATA_DIR", "./recorder-data"), "recorder data directory")
	root := fs.String("root", "/", "filesystem root to collect from")
	_ = fs.Parse(os.Args[1:])

	cfg := config.Load()
	cfg.RootFS = *root
	cfg.Version = version
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *master == "" {
		return errors.New("-master URL required (or set BLACKBOX_MASTER_URL)")
	}
	*master = strings.TrimRight(*master, "/")
	if !strings.HasPrefix(*master, "https://") && !strings.HasPrefix(*master, "http://127.0.0.1") && !strings.HasPrefix(*master, "http://localhost") {
		return errors.New("remote master URL must use HTTPS; plain HTTP is only allowed for loopback development")
	}
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	id, err := loadOrCreateIdentity(*dataDir)
	if err != nil {
		return err
	}
	token := *tokenFlag
	if token == "" {
		token = readToken(*dataDir)
	}
	mode := id.Mode
	if mode == "" {
		mode = "recorder"
	}
	// Enrollment flow when an invitation is provided and no credential exists yet.
	if *invite != "" && token == "" {
		proposed := *name
		if proposed == "" {
			proposed = id.Hostname
		}
		pe, err := fleet.Enroll(ctx, nil, *master, *invite, id.InstallationID, id.HostID, id.Hostname, proposed, "", version, "recorder-only")
		if err != nil {
			return err
		}
		fmt.Printf("Enrollment request %s created.\n", pe.EnrollmentID)
		fmt.Printf("Verification phrase: %s\n", pe.VerificationPhrase)
		fmt.Println("Approve this recorder on the master under Fleet > Pending, comparing the verification phrase above.")
		fmt.Println("Waiting for approval (no telemetry is sent until approved)...")
		ticker := time.NewTicker(2 * time.Second)
		approved := false
		for !approved {
			select {
			case <-ctx.Done():
				ticker.Stop()
				return ctx.Err()
			case <-ticker.C:
				status, _, err := fleet.PollEnrollment(ctx, nil, *master, pe.EnrollmentID, pe.PollSecret)
				if err != nil {
					logger.Debug("enrollment poll failed", "error", err)
					continue
				}
				switch status {
				case "approved":
					approved = true
				case "rejected", "cancelled":
					ticker.Stop()
					return fmt.Errorf("enrollment %s", status)
				}
			}
		}
		ticker.Stop()
		token = pe.Credential
		mode = "fleet"
		id.Mode = "fleet"
		if err := saveIdentity(*dataDir, id); err != nil {
			return err
		}
		if err := writeToken(*dataDir, token); err != nil {
			return err
		}
		logger.Info("recorder enrollment approved; credential stored", "path", filepath.Join(*dataDir, "recorder.token"))
	} else if token == "" {
		return errors.New("no recorder credential: provide -token, set BLACKBOX_RECORDER_TOKEN, or enroll with -invite")
	}

	buf, err := recorder.OpenBuffer(recorder.BufferOptions{Path: filepath.Join(*dataDir, "recorder-buffer.db"), Stream: "recorder"})
	if err != nil {
		return fmt.Errorf("open local buffer: %w", err)
	}
	defer buf.Close()

	up := recorder.NewUploader(*master, token, buf, logger)
	if mode == "fleet" {
		up.Path = "/api/fleet/v1/batches"
	}
	opts := recorder.Options{
		Root: *root, HostID: id.HostID, Version: version,
		SampleInterval: cfg.SampleInterval, ProcessInterval: cfg.ProcessInterval,
		FSInterval: cfg.FSInterval, ContainerInterval: cfg.ContainerInterval,
		FlushInterval: cfg.FlushInterval,
		DockerSocket: cfg.DockerSocket, DockerEnabled: cfg.DockerEnabled,
		JournalEnabled: cfg.JournalEnabled, LogPaths: cfg.LogPaths, ChangePaths: cfg.ChangePaths,
	}
	engine := recorder.NewEngine(opts, buf, nil, logger)
	logger.Info("BlackBox recorder starting", "host_id", id.HostID, "hostname", id.Hostname, "master", *master, "mode", mode, "root", *root)
	errCh := make(chan error, 2)
	go func() { errCh <- engine.Run(ctx) }()
	go func() { errCh <- up.Run(ctx) }()
	select {
	case <-ctx.Done():
		rows, bytes := buf.Stats(context.Background())
		logger.Info("recorder stopping", "buffered_rows", rows, "buffered_bytes", bytes)
		time.Sleep(500 * time.Millisecond) // allow final flush into buffer
		return nil
	case err := <-errCh:
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		return nil
	}
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func envFirstDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
