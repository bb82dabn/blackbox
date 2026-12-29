package store

import (
	"context"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

func TestQuietHoursCRUDAndWindows(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	// Empty by default.
	if s.InQuietHours(ctx, time.Now().UTC().UnixMilli()) {
		t.Fatal("quiet hours active with no schedules")
	}
	// Invalid input rejected.
	bad := model.QuietHours{StartMinute: 2000, EndMinute: 100, Timezone: "UTC", Enabled: true}
	if err := s.CreateQuietHours(ctx, &bad); err == nil {
		t.Fatal("out-of-range minute accepted")
	}
	badTZ := model.QuietHours{StartMinute: 0, EndMinute: 60, Timezone: "Not/A_Zone", Enabled: true}
	if err := s.CreateQuietHours(ctx, &badTZ); err == nil {
		t.Fatal("invalid timezone accepted")
	}
	// Overnight schedule 22:00 -> 07:00 in America/New_York.
	q := model.QuietHours{StartMinute: 22 * 60, EndMinute: 7 * 60, Timezone: "America/New_York", Enabled: true}
	if err := s.CreateQuietHours(ctx, &q); err != nil {
		t.Fatal(err)
	}
	if q.ID == "" || q.Timezone != "America/New_York" {
		t.Fatalf("created quiet hours = %+v", q)
	}
	loc, _ := time.LoadLocation("America/New_York")
	at := func(y int, m time.Month, d, hh, mm int) int64 {
		return time.Date(y, m, d, hh, mm, 0, 0, loc).UTC().UnixMilli()
	}
	// 2026-01-15: EST = UTC-5.
	if !s.InQuietHours(ctx, at(2026, 1, 15, 23, 30)) {
		t.Fatal("23:30 local should be quiet")
	}
	if !s.InQuietHours(ctx, at(2026, 1, 16, 6, 59)) {
		t.Fatal("06:59 local should be quiet (wraps midnight)")
	}
	if s.InQuietHours(ctx, at(2026, 1, 16, 7, 0)) {
		t.Fatal("07:00 local should not be quiet (exclusive end)")
	}
	if s.InQuietHours(ctx, at(2026, 1, 15, 21, 59)) {
		t.Fatal("21:59 local should not be quiet (exclusive start)")
	}
	if s.InQuietHours(ctx, at(2026, 1, 15, 14, 0)) {
		t.Fatal("14:00 local should not be quiet")
	}
	// Disabled schedule is ignored.
	q.Enabled = false
	if err := s.CreateQuietHours(ctx, &q); err != nil {
		t.Fatal(err)
	}
	if s.InQuietHours(ctx, at(2026, 1, 15, 23, 30)) {
		t.Fatal("disabled quiet hours should not suppress")
	}
	// List sees one record (upsert by id); delete removes it.
	list, err := s.ListQuietHours(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %d err=%v", len(list), err)
	}
	if err := s.DeleteQuietHours(ctx, q.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQuietHours(ctx, q.ID); err == nil {
		t.Fatal("deleting missing quiet hours should fail")
	}
	if _, err := s.QuietHoursByID(ctx, q.ID); err == nil {
		t.Fatal("quiet hours still found after delete")
	}
}
