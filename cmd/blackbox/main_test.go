package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

func TestCLIBackupAndRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// Create an initial database with one host and close it.
	st, err := store.Open(ctx, store.Options{Path: filepath.Join(dir, "blackbox.db")})
	if err != nil {
		t.Fatal(err)
	}
	h, err := st.EnsureLocalHost(ctx, "before-backup", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	_ = h

	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := cmdBackup([]string{"-data-dir", dir, "-out", backup}); err != nil {
		t.Fatalf("cmdBackup: %v", err)
	}
	if err := store.ValidateBackup(backup); err != nil {
		t.Fatalf("backup validation: %v", err)
	}

	// Mutate the database after the backup so restore can be distinguished.
	st, err = store.Open(ctx, store.Options{Path: filepath.Join(dir, "blackbox.db")})
	if err != nil {
		t.Fatal(err)
	}
	hostsBefore, _ := st.ListHosts(ctx)
	if len(hostsBefore) != 1 || hostsBefore[0].Hostname != "before-backup" {
		t.Fatalf("unexpected pre-restore hosts: %+v", hostsBefore)
	}

	// Restore must refuse while a process holds the data-directory lock.
	if err := cmdRestore([]string{"-data-dir", dir, "-in", backup}); err == nil {
		t.Fatal("restore succeeded while database lock was held")
	}
	// Mutate data after backup so restore must roll it back.
	if _, err := st.UpdateHostMetadata(ctx, hostsBefore[0].ID, func(h *model.Host) { h.DisplayName = "MUTATED" }); err != nil {
		t.Fatal(err)
	}
	afterMutate, _ := st.GetHost(ctx, hostsBefore[0].ID)
	if afterMutate.DisplayName != "MUTATED" {
		t.Fatalf("mutation did not persist: %+v", afterMutate)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Now restore should succeed and create a rollback copy.
	if err := cmdRestore([]string{"-data-dir", dir, "-in", backup}); err != nil {
		t.Fatalf("cmdRestore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blackbox.db.before-restore")); err != nil {
		t.Fatalf("rollback copy missing: %v", err)
	}
	// WAL/SHM should be removed by restore; opening works and migrations verify.
	st, err = store.Open(ctx, store.Options{Path: filepath.Join(dir, "blackbox.db")})
	if err != nil {
		t.Fatalf("open after restore: %v", err)
	}
	defer st.Close()
	hosts, err := st.ListHosts(ctx)
	if err != nil || len(hosts) != 1 || hosts[0].Hostname != "before-backup" || hosts[0].DisplayName != "before-backup" {
		t.Fatalf("restored hosts = %+v err=%v", hosts, err)
	}
	v, err := st.SchemaVersion(ctx)
	if err != nil || v < 2 {
		t.Fatalf("schema version after restore = %d err=%v", v, err)
	}

	// Invalid backup is rejected.
	bad := filepath.Join(t.TempDir(), "bad.db")
	_ = os.WriteFile(bad, []byte("not a sqlite database"), 0o600)
	if err := cmdRestore([]string{"-data-dir", dir, "-in", bad}); err == nil {
		t.Fatal("restore accepted an invalid backup file")
	}
	// Missing backup is rejected.
	if err := cmdRestore([]string{"-data-dir", dir, "-in", filepath.Join(t.TempDir(), "missing.db")}); err == nil {
		t.Fatal("restore accepted a missing backup file")
	}
}
