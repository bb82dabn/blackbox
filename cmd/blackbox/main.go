// Command blackbox is the BlackBox core server and CLI.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bb82dabn/blackbox/internal/app"
	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

const version = "0.1.0-beta.1"

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "migrate":
		err = cmdMigrate(args)
	case "version":
		fmt.Printf("BlackBox %s (protocol %d)\n", version, model.ProtocolVersion)
	case "setup-token":
		err = cmdSetupToken(args)
	case "admin":
		err = cmdAdmin(args)
	case "backup":
		err = cmdBackup(args)
	case "restore":
		err = cmdRestore(args)
	case "demo-seed":
		err = cmdDemoSeed(args)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`BlackBox — Rewind your server.

Usage:
  blackbox [serve] [flags]      Start core server and embedded recorder
  blackbox migrate              Apply embedded database migrations
  blackbox version              Print version
  blackbox setup-token          Print/create the first-run setup token
  blackbox admin create         Create an administrator from the CLI
  blackbox backup -out FILE     Create a consistent SQLite backup
  blackbox restore -in FILE     Restore a verified backup (server stopped)
  blackbox demo-seed            Seed synthetic demo data (separate demo DB)

Configuration is environment-driven (see .env.example).`)
}

func loadConfig(dataDirFlag string, demo, noRecorder bool) config.Config {
	if dataDirFlag != "" {
		os.Setenv("BLACKBOX_DATA_DIR", dataDirFlag)
	}
	if demo {
		os.Setenv("BLACKBOX_DEMO", "true")
	}
	cfg := config.Load()
	cfg.Version = version
	if noRecorder || demo {
		cfg.RecorderEnabled = false
	}
	return cfg
}

func openStore(ctx context.Context, cfg config.Config, logger *appLogger) (*store.Store, error) {
	return store.Open(ctx, store.Options{Path: cfg.DBPath})
}

type appLogger = struct{}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory (default env BLACKBOX_DATA_DIR or ./data)")
	demo := fs.Bool("demo", false, "run in isolated synthetic demo mode")
	noRecorder := fs.Bool("no-recorder", false, "do not run the embedded local recorder (dedicated hub/remote mode)")
	addr := fs.String("addr", "", "listen address override (default 127.0.0.1:7070)")
	_ = fs.Parse(args)
	cfg := loadConfig(*dataDir, *demo, *noRecorder)
	if *addr != "" {
		cfg.Addr = *addr
		cfg.BaseURL = "http://" + *addr
	}
	if cfg.Demo {
		// Extra safety: require the data directory to be dedicated to demo.
		base := strings.ToLower(filepath.Base(cfg.DataDir))
		if !strings.Contains(base, "demo") {
			return fmt.Errorf("demo mode requires an explicitly named demo data directory (e.g. BLACKBOX_DATA_DIR=./data/demo); refusing %q", cfg.DataDir)
		}
	}
	logger := app.NewLogger()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	st, err := openStore(ctx, cfg, nil)
	if err != nil {
		return err
	}
	box, err := secure.LoadOrCreateSecretBox(cfg.SecretKeyPath)
	if err != nil {
		_ = st.Close()
		return fmt.Errorf("load secret key: %w", err)
	}
	a := app.New(cfg, st, box, logger)
	return a.Run(ctx, nil)
}

func cmdMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	_ = fs.Parse(args)
	cfg := loadConfig(*dataDir, false, false)
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		return err
	}
	defer st.Close()
	v, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("migrations up to date: schema version %d\n", v)
	return nil
}

func cmdSetupToken(args []string) error {
	fs := flag.NewFlagSet("setup-token", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	_ = fs.Parse(args)
	cfg := loadConfig(*dataDir, false, false)
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if admins, _ := st.CountAdmins(ctx); admins > 0 {
		fmt.Println("an administrator already exists; the one-time setup token is no longer valid")
		return nil
	}
	tok, err := os.ReadFile(cfg.SetupTokenFile)
	if err != nil {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			return err
		}
		t := hex.EncodeToString(buf)
		if err := os.MkdirAll(filepath.Dir(cfg.SetupTokenFile), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(cfg.SetupTokenFile, []byte(t+"\n"), 0o600); err != nil {
			return err
		}
		tok = []byte(t)
	}
	fmt.Printf("Setup token file: %s\nSetup token: %s\nOpen %s/setup to continue.\n", cfg.SetupTokenFile, strings.TrimSpace(string(tok)), cfg.BaseURL)
	return nil
}

func cmdAdmin(args []string) error {
	if len(args) == 0 || args[0] != "create" {
		return errors.New("usage: blackbox admin create -username NAME [-display-name NAME] [-data-dir DIR] [-complete]")
	}
	fs := flag.NewFlagSet("admin create", flag.ExitOnError)
	username := fs.String("username", "", "administrator username")
	display := fs.String("display-name", "", "display name")
	dataDir := fs.String("data-dir", "", "data directory")
	complete := fs.Bool("complete", false, "mark setup complete")
	_ = fs.Parse(args[1:])
	if strings.TrimSpace(*username) == "" {
		return errors.New("-username required")
	}
	password := os.Getenv("BLACKBOX_ADMIN_PASSWORD")
	if len(password) < 10 {
		return errors.New("set BLACKBOX_ADMIN_PASSWORD to a password of at least 10 characters")
	}
	cfg := loadConfig(*dataDir, false, false)
	ctx := context.Background()
	st, err := openStore(ctx, cfg, nil)
	if err != nil {
		return err
	}
	defer st.Close()
	hash, err := secure.HashPassword(password, secure.DefaultArgon2Params)
	if err != nil {
		return err
	}
	u, err := st.CreateUser(ctx, model.User{Username: *username, DisplayName: *display, Role: "admin"}, hash)
	if err != nil {
		return err
	}
	_, _ = st.EnsureLocalHost(ctx, st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox"), version)
	_ = os.Remove(cfg.SetupTokenFile)
	if *complete {
		_ = st.SetSetting(ctx, store.SetSetupComplete, "true")
	}
	_ = st.AddAudit(ctx, "cli", "admin_created", u.ID, "", "local")
	fmt.Printf("administrator %q created (id %s)\n", u.Username, u.ID)
	return nil
}

func cmdBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	out := fs.String("out", "", "destination backup file")
	_ = fs.Parse(args)
	cfg := loadConfig(*dataDir, false, false)
	if *out == "" {
		*out = filepath.Join(cfg.DataDir, "backups", "blackbox-"+time.Now().UTC().Format("20060102-150405")+".db")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		return fmt.Errorf("open database (stop the running server first or use the API backup endpoint): %w", err)
	}
	defer st.Close()
	info, err := st.BackupTo(ctx, *out)
	if err != nil {
		return err
	}
	fmt.Printf("backup created: %s\nsize: %d bytes\nsha256: %s\n", info.Path, info.SizeBytes, info.SHA256)
	return nil
}

func cmdRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory")
	in := fs.String("in", "", "backup file to restore")
	_ = fs.Parse(args)
	if *in == "" {
		return errors.New("-in backup file required")
	}
	cfg := loadConfig(*dataDir, false, false)
	if err := store.ValidateBackup(*in); err != nil {
		return fmt.Errorf("invalid backup file: %w", err)
	}
	// Verify SQLite integrity before replacing anything.
	db, err := sql.Open("sqlite", "file:"+*in+"?mode=ro&_pragma=busy_timeout(3000)")
	if err != nil {
		return err
	}
	var integ string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integ); err != nil {
		db.Close()
		return fmt.Errorf("backup integrity check failed: %w", err)
	}
	db.Close()
	if !strings.EqualFold(strings.TrimSpace(integ), "ok") {
		return fmt.Errorf("backup integrity check failed: %s", integ)
	}
	// Ensure server is not running (lock file).
	lockPath := cfg.DBPath + ".lock"
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o750); err != nil {
		return err
	}
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		return errors.New("refusing to restore while a BlackBox process is running; stop it first")
	}
	defer func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		lf.Close()
	}()
	// Copy existing DB to a rollback file.
	if _, err := os.Stat(cfg.DBPath); err == nil {
		rollback := cfg.DBPath + ".before-restore"
		if err := copyFile(cfg.DBPath, rollback, 0o640); err != nil {
			return fmt.Errorf("write rollback copy: %w", err)
		}
		fmt.Printf("rollback copy: %s\n", rollback)
	}
	tmp := cfg.DBPath + ".restore.tmp"
	if err := copyFile(*in, tmp, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, cfg.DBPath); err != nil {
		return err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		_ = os.Remove(cfg.DBPath + suf)
	}
	fmt.Printf("restored %s to %s\n", *in, cfg.DBPath)
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func cmdDemoSeed(args []string) error {
	fs := flag.NewFlagSet("demo-seed", flag.ExitOnError)
	dataDir := fs.String("data-dir", "./data/demo", "dedicated demo data directory")
	_ = fs.Parse(args)
	base := strings.ToLower(filepath.Base(*dataDir))
	if !strings.Contains(base, "demo") {
		return errors.New("demo-seed requires a dedicated directory whose name contains \"demo\"")
	}
	os.Setenv("BLACKBOX_DEMO", "true")
	cfg := loadConfig(*dataDir, true, true)
	logger := app.NewLogger()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := app.SeedDemo(ctx, st, logger); err != nil {
		return err
	}
	fmt.Printf("demo data seeded in %s\nrun: blackbox serve -demo -data-dir %s\n", cfg.DBPath, *dataDir)
	return nil
}
