package app

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bb82dabn/blackbox/internal/store"
)

func TestSeedDemoIsolatedIdempotentAndRefusesRealData(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "demo", "blackbox.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDemo(ctx, st, logger); err != nil {
		t.Fatalf("seed demo: %v", err)
	}
	hosts, _ := st.ListHosts(ctx)
	if len(hosts) != 1 || hosts[0].ID != demoHostID || hosts[0].SourceKind != "demo" {
		t.Fatalf("demo hosts = %+v", hosts)
	}
	if hosts[0].DisplayName == "" || !contains(hosts[0].DisplayName, "DEMO") {
		t.Fatalf("demo host not clearly labeled: %q", hosts[0].DisplayName)
	}
	if st.LocalHostID(ctx) != demoHostID {
		t.Fatalf("local host id = %q", st.LocalHostID(ctx))
	}
	if !st.IsSetupComplete(ctx) {
		t.Fatal("demo setup not marked complete")
	}
	admins, _ := st.CountAdmins(ctx)
	if admins != 1 {
		t.Fatalf("demo admins = %d, want 1", admins)
	}
	u, err := st.GetUserByUsername(ctx, "demo")
	if err != nil || u.Role != "admin" {
		t.Fatalf("demo admin = %+v err=%v", u, err)
	}
	// Labeled synthetic data in every section.
	latest, _ := st.QueryLatestSample(ctx, demoHostID)
	if latest == nil || !latest.Synthetic {
		t.Fatalf("demo sample not synthetic: %+v", latest)
	}
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: demoHostID, Limit: 50})
	if len(incs) < 8 {
		t.Fatalf("demo incidents = %d, want all scenarios", len(incs))
	}
	for _, inc := range incs {
		if !inc.Synthetic {
			t.Fatalf("demo incident not labeled synthetic: %+v", inc.Title)
		}
		if val, _ := st.GetIncident(ctx, inc.ID); len(val.Evidence) == 0 || len(val.Causes) == 0 {
			t.Fatalf("demo incident missing evidence/causes: %+v", inc.Title)
		}
	}
	// Idempotent: re-running does not duplicate hosts, samples or incidents.
	beforeSamples := st.CountSamplesInRange(ctx, demoHostID, 0, latest.TS+86400000)
	if err := SeedDemo(ctx, st, logger); err != nil {
		t.Fatalf("second seed: %v", err)
	}
	hosts2, _ := st.ListHosts(ctx)
	incs2, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: demoHostID, Limit: 50})
	afterSamples := st.CountSamplesInRange(ctx, demoHostID, 0, latest.TS+86400000)
	if len(hosts2) != 1 || len(incs2) != len(incs) || afterSamples != beforeSamples {
		t.Fatalf("demo seed not idempotent: hosts %d->%d incidents %d->%d samples %d->%d", len(hosts), len(hosts2), len(incs), len(incs2), beforeSamples, afterSamples)
	}

	// Refuses to seed into a database with an existing real host.
	st2, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "real.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if _, err := st2.EnsureLocalHost(ctx, "real-production-host", "0.1.0"); err != nil {
		t.Fatal(err)
	}
	if err := SeedDemo(ctx, st2, logger); err == nil {
		t.Fatal("demo seed succeeded on a database containing a real host")
	}
	hostsReal, _ := st2.ListHosts(ctx)
	if len(hostsReal) != 1 || hostsReal[0].Hostname != "real-production-host" {
		t.Fatalf("real database was modified: %+v", hostsReal)
	}
	if samples := st2.CountSamplesInRange(ctx, hostsReal[0].ID, 0, 1<<62); samples != 0 {
		t.Fatalf("demo data leaked into real database: %d samples", samples)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

