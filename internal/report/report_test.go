package report

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

func TestBuildRenderAndBriefing(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "r.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	host, err := st.EnsureLocalHost(ctx, "report-host", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().UnixMilli()
	now = now - now%5000
	// Seed samples, fs, container, service result and an incident.
	for i := 0; i < 12; i++ {
		ts := now - int64(11-i)*5000
		_, err := st.Ingest(ctx, store.IngestRequest{SourceID: "src", HostID: host.ID, Kind: "local", UpdateLiveness: true, Batch: model.Batch{
			Version: 1, ID: "b" + time.UnixMilli(ts).String(), Stream: "s", Seq: int64(i + 1),
			Samples: []model.HostSample{{TS: ts, CPUPct: float64(10 + i), MemTotal: 1000, MemAvailable: int64(500 - i*10), DiskUsedPct: float64(50 + i)}},
			Filesystems: []model.FSSample{{TS: ts, Mount: "/", Device: "/dev/sda1", FSType: "ext4", TotalBytes: 1000, UsedBytes: int64(500 + i*10), FreeBytes: int64(500 - i*10), UsedPct: float64(50 + i)}},
			Containers: []model.ContainerSnapshot{{TS: ts, ContainerID: "c1", Name: "web", Image: "web:1", State: "running", Health: "healthy"}},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	check := model.ServiceCheck{HostID: host.ID, Name: "Web", Kind: "http", Target: "http://localhost:1/healthz", Enabled: true}
	if err := st.CreateServiceCheck(ctx, &check); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertServiceResult(ctx, &model.ServiceCheckResult{CheckID: check.ID, HostID: host.ID, TS: now, OK: true, LatencyMs: 12}); err != nil {
		t.Fatal(err)
	}
	// Briefing with no incidents yet.
	empty, err := BuildBriefing(ctx, st, []string{host.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty.Text, "No incidents were recorded") {
		t.Fatalf("empty briefing invented incidents: %q", empty.Text)
	}
	incID, _, err := st.ApplyFinding(ctx, store.Finding{
		HostID: host.ID, DedupeKey: "test:disk", RuleID: "disk_space", Title: "Disk nearly full", Category: "disk_space_exhaustion",
		Severity: "critical", Status: "active", StartTS: now - 10*60_000, Confidence: 95, ConfidenceExpl: "Deterministic rule matched",
		Description: "Filesystem / reached 99% usage.",
		Causes:      []model.Cause{{Label: "Scheduled backup activity", Relation: "likely", Confidence: 75, Explanation: "Backup preceded growth.", Factors: []string{"log correlation"}}},
		Steps:       []string{"Free space", "Review backup retention"},
		Evidence:    []model.Evidence{{Kind: "metric", TS: now - 5*60_000, Label: "Filesystem / 99% full", Detail: "free=1%", Observed: true, Relation: "confirmed"}},
		AffectedContainers: []string{"web"}, AffectedServices: []string{"Web"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Build(ctx, st, Query{Kind: "health", HostIDs: []string{host.ID}, From: now - 3600_000, To: now})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Title == "" || len(rep.Summary) == 0 || len(rep.Incidents) != 1 {
		t.Fatalf("report = %+v", rep)
	}
	if len(rep.Metrics) == 0 || len(rep.Storage) == 0 || len(rep.Containers) == 0 || len(rep.Services) == 0 {
		t.Fatalf("report sections missing: metrics=%d storage=%d containers=%d services=%d", len(rep.Metrics), len(rep.Storage), len(rep.Containers), len(rep.Services))
	}
	for _, format := range []string{"json", "html", "csv", "pdf"} {
		data, ctype, err := Render(rep, format)
		if err != nil || len(data) < 50 {
			t.Fatalf("render %s: len=%d err=%v", format, len(data), err)
		}
		switch format {
		case "json":
			var decoded Report
			if err := json.Unmarshal(data, &decoded); err != nil || decoded.Title != rep.Title {
				t.Fatalf("json roundtrip failed: %v", err)
			}
			if !strings.Contains(ctype, "application/json") {
				t.Fatalf("json content type = %s", ctype)
			}
		case "html":
			if !strings.Contains(string(data), "<html") || !strings.Contains(string(data), "Disk nearly full") {
				t.Fatal("html missing content")
			}
		case "csv":
			if !strings.Contains(string(data), "section,key,value") || !strings.Contains(string(data), "Disk nearly full") {
				t.Fatal("csv missing header or incident")
			}
		case "pdf":
			if !strings.HasPrefix(string(data), "%PDF") {
				t.Fatal("pdf missing header")
			}
		}
	}
	if _, _, err := Render(rep, "docx"); err == nil {
		t.Fatal("unsupported format should error")
	}
	// Incident report includes evidence, causes, steps and feedback state.
	irep, err := BuildIncident(ctx, st, incID, "")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(irep.Summary, "\n")
	for _, sec := range irep.Sections {
		all += "\n" + sec.Title + "\n" + strings.Join(sec.Lines, "\n")
	}
	for _, want := range []string{"Filesystem / 99% full", "Scheduled backup activity", "Free space", "Review backup retention", "Disk nearly full"} {
		if !strings.Contains(all, want) {
			t.Fatalf("incident report missing %q", want)
		}
	}
	if irep.Incident == nil || irep.Incident.ID != incID {
		t.Fatal("incident report missing incident")
	}
	// Briefing now includes the incident from recorded data.
	b, err := BuildBriefing(ctx, st, []string{host.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.Text, "Disk nearly full") || !strings.Contains(b.Text, "1 incident") {
		t.Fatalf("briefing = %q", b.Text)
	}
}
