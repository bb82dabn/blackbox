package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

func newTestStore(t *testing.T) (*Store, *int64) {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixMilli()
	clock := &now
	s, err := Open(context.Background(), Options{
		Path: filepath.Join(t.TempDir(), "blackbox.db"),
		Now:  func() time.Time { return time.UnixMilli(*clock).UTC() },
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, clock
}

func TestOpenMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "bb.db")
	s, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	v, err := s.SchemaVersion(ctx)
	if err != nil || v < 2 {
		t.Fatalf("schema version = %d, err = %v", v, err)
	}
	rep, err := s.Migrate(ctx)
	if err != nil || len(rep.Applied) != 0 {
		t.Fatalf("second migrate applied %v err %v", rep.Applied, err)
	}
	// A second process must be rejected while the first holds the lock.
	if _, err := Open(ctx, Options{Path: path}); err == nil {
		t.Fatal("expected lock conflict opening same database twice")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	s2, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
}

func TestHashPassword(t *testing.T) {
	h, err := secure.HashPassword("correct horse battery staple", secure.TestArgon2Params)
	if err != nil {
		t.Fatal(err)
	}
	if !secure.VerifyPassword("correct horse battery staple", h) {
		t.Fatal("password did not verify")
	}
	if secure.VerifyPassword("wrong", h) {
		t.Fatal("wrong password verified")
	}
}

func TestSecretBoxRoundTrip(t *testing.T) {
	box, err := secure.LoadOrCreateSecretBox(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	ct, err := box.Encrypt("super-secret-token")
	if err != nil {
		t.Fatal(err)
	}
	if ct == "super-secret-token" {
		t.Fatal("secret stored in plaintext")
	}
	pt, err := box.Decrypt(ct)
	if err != nil || pt != "super-secret-token" {
		t.Fatalf("decrypt = %q, %v", pt, err)
	}
}

func TestIngestIdempotencyAndConflict(t *testing.T) {
	ctx := context.Background()
	s, clock := newTestStore(t)
	h, err := s.EnsureLocalHost(ctx, "testhost", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	ts := *clock
	batch := model.Batch{
		Version: model.ProtocolVersion,
		ID:      "batch-1",
		Stream:  "local",
		Seq:     1,
		SentAt:  ts,
		Samples: []model.HostSample{{TS: ts, CPUPct: 42.5, MemTotal: 1000, MemAvailable: 400, MemUsed: 600, Load1: 1.2}},
		Filesystems: []model.FSSample{{TS: ts, Mount: "/", Device: "/dev/sda1", FSType: "ext4", TotalBytes: 1000, UsedBytes: 300, FreeBytes: 700, UsedPct: 30}},
		Events: []model.Event{{ID: "evt-1", TS: ts, Kind: "system", Severity: "warning", Source: "test", Title: "Test event"}},
		Logs:   []model.LogEntry{{TS: ts, Source: "app", Severity: "info", Message: "hello password=supersecretvalue"}},
	}
	req := IngestRequest{SourceID: "src-1", HostID: h.ID, Batch: batch, Kind: "local", UpdateLiveness: true}
	res, err := s.Ingest(ctx, req)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if res.Duplicate || res.Accepted["samples"] != 1 || res.Accepted["events"] != 1 || res.Accepted["logs"] != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	// Duplicate batch id returns duplicate ack and stores nothing twice.
	res2, err := s.Ingest(ctx, req)
	if err != nil {
		t.Fatalf("duplicate ingest: %v", err)
	}
	if !res2.Duplicate {
		t.Fatal("expected duplicate ack")
	}
	// Same seq different batch id is a conflict.
	conflict := batch
	conflict.ID = "batch-other"
	if _, err := s.Ingest(ctx, IngestRequest{SourceID: "src-1", HostID: h.ID, Batch: conflict}); err == nil {
		t.Fatal("expected conflict for reused sequence")
	}
	// Logs were redacted before storage.
	logs, err := s.QueryLogs(ctx, LogQuery{HostID: h.ID, Query: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Message == "hello password=supersecretvalue" || !logs[0].Redacted {
		t.Fatalf("log not redacted: %+v", logs)
	}
	// Rollup series available at 5s resolution.
	ser, err := s.QuerySeries(ctx, h.ID, "cpu_pct", "", ts-1000, ts+1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(ser.Points) != 1 || ser.Points[0].Avg != 42.5 {
		t.Fatalf("series = %+v", ser)
	}
}

func TestRollupsAggregateAndLateSamples(t *testing.T) {
	ctx := context.Background()
	s, clock := newTestStore(t)
	h, _ := s.EnsureLocalHost(ctx, "testhost", "0.1.0")
	base := *clock
	base = base - (base % 60000) // align to minute
	mk := func(id string, seq int64, ts int64, cpu float64) IngestRequest {
		return IngestRequest{SourceID: "src", HostID: h.ID, Batch: model.Batch{
			Version: 1, ID: id, Stream: "s", Seq: seq, SentAt: ts,
			Samples: []model.HostSample{{TS: ts, CPUPct: cpu}},
		}}
	}
	if _, err := s.Ingest(ctx, mk("b1", 1, base+5000, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest(ctx, mk("b2", 2, base+20000, 30)); err != nil {
		t.Fatal(err)
	}
	// Late out-of-order sample within the same minute.
	if _, err := s.Ingest(ctx, mk("b3", 3, base+10000, 20)); err != nil {
		t.Fatal(err)
	}
	// Duplicate retry of b1 must not double count.
	if _, err := s.Ingest(ctx, mk("b1", 1, base+5000, 10)); err != nil {
		t.Fatal(err)
	}
	ser, err := s.QuerySeries(ctx, h.ID, "cpu_pct", "", base, base+59999, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(ser.Points) != 1 {
		t.Fatalf("points = %d", len(ser.Points))
	}
	p := ser.Points[0]
	if p.Count != 3 || p.Avg != 20 || p.Min != 10 || p.Max != 30 {
		t.Fatalf("rollup wrong: %+v", p)
	}
	// Last should be the sample with the newest observed ts (20s -> 30).
	if p.Last != 30 {
		t.Fatalf("last = %v, want 30", p.Last)
	}
}

func TestFleetEnrollmentAndSharing(t *testing.T) {
	ctx := context.Background()
	s, clock := newTestStore(t)
	h, _ := s.EnsureLocalHost(ctx, "masterhost", "0.1.0")
	// Force master mode.
	if err := s.SetSetting(ctx, SetFleetMode, "master"); err != nil {
		t.Fatal(err)
	}
	inv, err := s.CreateInvitation(ctx, "admin", *clock+10*60*1000, "test invite")
	if err != nil {
		t.Fatal(err)
	}
	poll, _ := secure.Token(24)
	cred, _ := secure.Token(32)
	enr, err := s.BeginEnrollment(ctx, EnrollmentBeginRequest{
		InvitationCode: inv.Code, InstallationID: "inst-member-1", HostID: "host-member-1",
		Hostname: "node1", Name: "Node One", Fingerprint: "fp-1",
		PollSecretHash: secure.HashToken(poll), CredentialHash: secure.HashToken(cred),
		CredentialPrefix: secure.Prefix(cred), MemberKind: "full",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Reusing invitation must fail.
	if _, err := s.BeginEnrollment(ctx, EnrollmentBeginRequest{
		InvitationCode: inv.Code, InstallationID: "inst-member-2", HostID: "host-member-2", Fingerprint: "fp-2",
		PollSecretHash: secure.HashToken("p"), CredentialHash: secure.HashToken("c"),
	}); err == nil {
		t.Fatal("expected used invitation rejection")
	}
	// Unapproved credential must not authenticate.
	if _, err := s.FindFleetMemberByCredential(ctx, cred); err == nil {
		t.Fatal("unapproved member authenticated")
	}
	member, err := s.ApproveEnrollment(ctx, enr.ID, "admin", "Node One", "prod", model.DefaultSharedCategories)
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.FindFleetMemberByCredential(ctx, cred)
	if err != nil || found.HostID != "host-member-1" || found.Paused {
		t.Fatalf("member auth: %+v err=%v", found, err)
	}
	if member.HostID != "host-member-1" {
		t.Fatalf("member host = %s", member.HostID)
	}
	// Member ingest enforces declared allowed categories and rewrites host id.
	if err := s.SetSetting(ctx, SetFleetMode, "member"); err != nil {
		t.Fatal(err)
	}
	// CommitLocal on the master host should enqueue shared categories only.
	if _, err := s.CommitLocal(ctx, h.ID, model.Batch{
		Version: 1, ID: "local-out", Stream: "local", Seq: 1,
		Samples:  []model.HostSample{{TS: *clock, CPUPct: 5}},
		Logs:     []model.LogEntry{{TS: *clock, Source: "app", Message: "private log line"}},
		Processes: []model.ProcessSample{{TS: *clock, PID: 1, Name: "secret-proc"}},
	}, []string{model.CatMetrics}, false); err != nil {
		t.Fatal(err)
	}
	row, err := s.NextOutbox(ctx, "fleet", *clock+1)
	if err != nil {
		t.Fatalf("outbox: %v", err)
	}
	var shared model.Batch
	if err := json.Unmarshal(row.Payload, &shared); err != nil {
		t.Fatal(err)
	}
	if len(shared.Samples) != 1 || len(shared.Logs) != 0 || len(shared.Processes) != 0 {
		t.Fatalf("shared payload leaked categories: %+v", shared)
	}
}

func TestRetentionDeletesOldDataPreservesIncidents(t *testing.T) {
	ctx := context.Background()
	s, clock := newTestStore(t)
	h, _ := s.EnsureLocalHost(ctx, "testhost", "0.1.0")
	now := *clock
	old := now - 40*24*3600*1000
	_, err := s.Ingest(ctx, IngestRequest{SourceID: "src", HostID: h.ID, Batch: model.Batch{
		Version: 1, ID: "b-old", Stream: "s", Seq: 1,
		Samples: []model.HostSample{{TS: old, CPUPct: 99}},
		Logs:    []model.LogEntry{{TS: old, Source: "app", Message: "old log"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ApplyFinding(ctx, Finding{HostID: h.ID, DedupeKey: "k1", Title: "Disk full", Category: "disk", Severity: "critical", Status: "active", StartTS: now - 50*24*3600*1000}); err != nil {
		t.Fatal(err)
	}
	rep, err := s.RunRetention(ctx, RetentionPolicy{Raw: 7 * 24 * time.Hour, OneMin: 30 * 24 * time.Hour, Logs: 7 * 24 * time.Hour, Incidents: 365 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Deleted["host_samples"] == 0 || rep.Deleted["logs"] == 0 {
		t.Fatalf("retention did not delete: %+v", rep.Deleted)
	}
	incs, _ := s.ListIncidents(ctx, IncidentFilter{HostID: h.ID})
	if len(incs) != 1 {
		t.Fatalf("active incident was deleted: %+v", incs)
	}
}

func TestIncidentDedupeEvidenceAndFeedback(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	h, _ := s.EnsureLocalHost(ctx, "testhost", "0.1.0")
	now := s.NowMS()
	f := Finding{HostID: h.ID, DedupeKey: "rule:cpu", RuleID: "cpu", Title: "CPU saturation", Category: "cpu_saturation",
		Severity: "critical", Status: "active", StartTS: now - 60000, Confidence: 90, ConfidenceExpl: "test",
		Causes: []model.Cause{{Label: "Backup process", Relation: "likely", Confidence: 70, Explanation: "x"}},
		Evidence: []model.Evidence{{Kind: "metric", TS: now - 30000, Label: "cpu 99%", Detail: "observed"}}}
	id1, created, err := s.ApplyFinding(ctx, f)
	if err != nil || !created {
		t.Fatalf("apply1: %v created=%v", err, created)
	}
	// Feedback then rerun should preserve feedback and not duplicate evidence.
	label := "Backup process"
	fb := "confirmed"
	if _, err := s.UpdateIncidentWorkflow(ctx, id1, IncidentWorkflowUpdate{CauseLabel: label, CauseFeedback: fb, Actor: "admin", Ack: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	f.Description = "updated"
	id2, created2, err := s.ApplyFinding(ctx, f)
	if err != nil || created2 || id2 != id1 {
		t.Fatalf("apply2: id=%s created=%v err=%v", id2, created2, err)
	}
	inc, err := s.GetIncident(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if len(inc.Evidence) != 1 {
		t.Fatalf("evidence duplicated: %d", len(inc.Evidence))
	}
	if len(inc.Causes) != 1 || inc.Causes[0].Feedback != "confirmed" {
		t.Fatalf("feedback lost: %+v", inc.Causes)
	}
	if inc.AcknowledgedAt == nil || inc.AcknowledgedBy != "admin" {
		t.Fatalf("ack lost: %+v", inc)
	}
	// Resolve, then active again should create a new episode.
	rs := "resolved"
	if _, err := s.UpdateIncidentWorkflow(ctx, id1, IncidentWorkflowUpdate{Status: &rs, Actor: "admin"}); err != nil {
		t.Fatal(err)
	}
	id3, created3, err := s.ApplyFinding(ctx, f)
	if err != nil || !created3 || id3 == id1 {
		t.Fatalf("recurrence: id=%s created=%v err=%v", id3, created3, err)
	}
	inc3, _ := s.GetIncident(ctx, id3)
	if inc3.HistoricalCount != 1 {
		t.Fatalf("historical count = %d", inc3.HistoricalCount)
	}
}

func boolPtr(v bool) *bool { return &v }

var _ = sql.ErrNoRows
