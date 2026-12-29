package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

type fleetHostCard struct {
	Host             model.Host `json:"host"`
	Latest           *model.HostSample `json:"latest_sample"`
	SampleAgeMS      int64      `json:"sample_age_ms"`
	HasData          bool       `json:"has_data"`
	CPU              float64    `json:"cpu_pct"`
	MemUsedPct       float64    `json:"mem_used_pct"`
	DiskUsedPct      float64    `json:"disk_used_pct"`
	NetRxBps         float64    `json:"net_rx_bps"`
	NetTxBps         float64    `json:"net_tx_bps"`
	UptimeSec        int64      `json:"uptime_sec"`
	ContainersTotal  int        `json:"containers_total"`
	ContainersRunning int       `json:"containers_running"`
	ContainersStopped int       `json:"containers_stopped"`
	ContainersUnhealthy int     `json:"containers_unhealthy"`
	ActiveIncidents  int        `json:"active_incidents"`
	Sparkline        []float64  `json:"sparkline"`
	NotShared        bool       `json:"not_shared,omitempty"`
}

func (s *Server) handleFleetOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	now := time.Now().UTC().UnixMilli()
	from, to := parseRange(r, 60*60*1000)
	careAt := parseQueryInt64(r, "at", 0)
	evalAt := now
	if careAt > 0 {
		evalAt = careAt
	}
	hosts, err := s.st.ListHosts(ctx)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	hosts = s.accessibleHosts(ctx, u, hosts)
	total := len(hosts)
	summary := map[string]any{
		"hosts_total": total, "reporting": 0, "stale": 0, "unreachable": 0, "pending": 0,
		"active_critical": 0, "unhealthy_containers": 0, "coverage_hosts": 0, "coverage_total": total,
		"coverage_pct": 0.0, "generated_at": now, "from": from, "to": to,
	}
	cards := make([]fleetHostCard, 0, len(hosts))
	unhealthy := 0
	activeCritical := 0
	coverage := 0
	for _, h := range hosts {
		card := fleetHostCard{Host: h, Sparkline: []float64{}}
		switch h.Connectivity {
		case "reporting":
			summary["reporting"] = summary["reporting"].(int) + 1
		case "stale":
			summary["stale"] = summary["stale"].(int) + 1
		case "unreachable":
			summary["unreachable"] = summary["unreachable"].(int) + 1
		default:
			summary["pending"] = summary["pending"].(int) + 1
		}
		var sm *model.HostSample
		if careAt > 0 {
			sm, _ = s.st.QuerySampleAt(ctx, h.ID, evalAt)
		} else {
			sm, _ = s.st.QueryLatestSample(ctx, h.ID)
		}
		// Do not present old last-known metrics as fresh: include age and mark
		// stale/unreachable hosts explicitly.
		if sm != nil {
			card.Latest = sm
			card.HasData = true
			card.SampleAgeMS = evalAt - sm.TS
			if card.SampleAgeMS < 0 {
				card.SampleAgeMS = 0
			}
			card.CPU = sm.CPUPct
			if sm.MemTotal > 0 {
				card.MemUsedPct = 100 * float64(sm.MemTotal-sm.MemAvailable) / float64(sm.MemTotal)
			}
			card.DiskUsedPct = sm.DiskUsedPct
			card.NetRxBps = sm.NetRxBps
			card.NetTxBps = sm.NetTxBps
			card.UptimeSec = sm.UptimeSec
		}
		containers, _ := s.st.QueryContainersAt(ctx, h.ID, evalAt, 10*60*1000)
		card.ContainersTotal = len(containers)
		for _, c := range containers {
			if c.State == "running" {
				card.ContainersRunning++
			} else {
				card.ContainersStopped++
			}
			if c.Health == "unhealthy" {
				card.ContainersUnhealthy++
				unhealthy++
			}
		}
		incs, _ := s.st.ActiveIncidentsAt(ctx, []string{h.ID}, evalAt)
		card.ActiveIncidents = len(incs)
		for _, inc := range incs {
			if model.SeverityRank[inc.Severity] >= model.SeverityRank["critical"] {
				activeCritical++
			}
		}
		if ser, err := s.st.QuerySeries(ctx, h.ID, "cpu_pct", "", evalAt-60*60*1000, evalAt, 60); err == nil {
			for _, p := range ser.Points {
				card.Sparkline = append(card.Sparkline, p.Avg)
			}
		}
		// Coverage: any sample in the requested range.
		if s.st.CountSamplesInRange(ctx, h.ID, from, to) > 0 {
			coverage++
		}
		cards = append(cards, card)
	}
	summary["active_critical"] = activeCritical
	summary["unhealthy_containers"] = unhealthy
	summary["coverage_hosts"] = coverage
	if total > 0 {
		summary["coverage_pct"] = 100 * float64(coverage) / float64(total)
	}
	// Combined incident feed (active + recent).
	incidents, _ := s.st.ListIncidents(ctx, store.IncidentFilter{From: now - 24*3600*1000, To: now, Limit: 50})
	var scoped []model.Incident
	for _, inc := range incidents {
		if s.canAccessHost(ctx, u, inc.HostID) {
			scoped = append(scoped, inc)
		}
	}
	// Most constrained hosts by max(cpu, mem, disk).
	constrained := append([]fleetHostCard(nil), cards...)
	sort.SliceStable(constrained, func(i, j int) bool {
		return maxFloat(constrained[i].CPU, constrained[i].MemUsedPct, constrained[i].DiskUsedPct) >
			maxFloat(constrained[j].CPU, constrained[j].MemUsedPct, constrained[j].DiskUsedPct)
	})
	if len(constrained) > 8 {
		constrained = constrained[:8]
	}
	sort.SliceStable(cards, func(i, j int) bool { return cards[i].Host.DisplayNameOr() < cards[j].Host.DisplayNameOr() })
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary, "hosts": cards, "incidents": scoped, "constrained": constrained,
		"fleet_mode": s.st.FleetMode(ctx), "stale_after_sec": s.st.GetIntSetting(ctx, store.SetStaleAfterSec, 45),
		"unreachable_after_sec": s.st.GetIntSetting(ctx, store.SetUnreachableAfterSec, 90),
	})
}

func maxFloat(vals ...float64) float64 {
	m := 0.0
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}

func (s *Server) handleFleetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	writeJSON(w, http.StatusOK, map[string]any{
		"fleet_mode": s.st.FleetMode(ctx),
		"master_url": s.st.GetSettingDefault(ctx, store.SetMasterURL, ""),
		"configured_master_url": s.cfg.BaseURL,
		"installation_id": s.st.InstallationID(ctx),
		"local_host_id": s.st.LocalHostID(ctx),
		"has_pending_enrollment": s.hasPendingEnrollment(ctx),
	})
}

func (s *Server) handleFleetSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FleetMode string `json:"fleet_mode"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	mode := strings.TrimSpace(req.FleetMode)
	if mode != "standalone" && mode != "master" && mode != "member" {
		writeError(w, http.StatusUnprocessableEntity, "fleet_mode must be standalone, master or member")
		return
	}
	if mode == "member" {
		if s.st.GetSettingDefault(ctx, store.SetMasterURL, "") == "" || s.st.GetSettingDefault(ctx, store.SetMemberCredHash, "") == "" && s.st.GetSettingDefault(ctx, store.SetMasterCredential, "") == "" {
			writeError(w, http.StatusConflict, "use Connect to master with an invitation first")
			return
		}
	}
	if mode == "master" {
		// Reject accidental nested master if this install is already connected
		// as a member.
		if s.st.GetSettingDefault(ctx, store.SetMasterURL, "") != "" {
			writeError(w, http.StatusConflict, "disconnect from master before enabling master mode")
			return
		}
	}
	if err := s.st.SetSetting(ctx, store.SetFleetMode, mode); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_mode_changed", mode, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"fleet_mode": mode})
}

// --- Invitations & enrollment ---

func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	if s.st.FleetMode(r.Context()) != "master" {
		writeError(w, http.StatusConflict, "enable master mode under Fleet settings before creating invitations")
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if r.Body != nil {
		// Body is optional.
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if len(req.Note) > 200 {
		writeError(w, http.StatusUnprocessableEntity, "note too long")
		return
	}
	u := userFrom(r.Context())
	expires := time.Now().UTC().Add(10 * time.Minute).UnixMilli()
	inv, err := s.st.CreateInvitation(r.Context(), u.Username, expires, strings.TrimSpace(req.Note))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.AddAudit(r.Context(), u.Username, "fleet_invitation_created", inv.ID, "", s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation": inv, "master_url": s.cfg.BaseURL,
		"expires_in_seconds": 600,
		"note": "The invitation code is shown once. Secrets are never placed in URLs or logs.",
	})
}

func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListInvitations(r.Context(), 100)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": items})
}

func (s *Server) handleListEnrollments(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	items, err := s.st.ListEnrollments(r.Context(), status)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enrollments": items})
}

func (s *Server) handleApproveEnrollment(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req struct {
		Name             string   `json:"name"`
		Group            string   `json:"group"`
		SharedCategories []string `json:"shared_categories"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.SharedCategories) == 0 {
		req.SharedCategories = model.DefaultSharedCategories
	}
	if _, err := model.NormalizeCategories(req.SharedCategories); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	actor := userFrom(r.Context())
	member, err := s.st.ApproveEnrollment(r.Context(), id, actor.Username, strings.TrimSpace(req.Name), strings.TrimSpace(req.Group), req.SharedCategories)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.AddAudit(r.Context(), actor.Username, "fleet_enrollment_approved", id, "host="+member.HostID, s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"member": member})
}

func (s *Server) handleRejectEnrollment(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	actor := userFrom(r.Context())
	if err := s.st.RejectEnrollment(r.Context(), id, actor.Username, req.Note); err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.AddAudit(r.Context(), actor.Username, "fleet_enrollment_rejected", id, req.Note, s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListFleetMembers(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	// Non-admins only see members whose hosts they can access.
	u := userFrom(r.Context())
	if u.Role != "admin" {
		var out []model.FleetMember
		for _, m := range items {
			if s.canAccessHost(r.Context(), u, m.HostID) {
				// Remove credential prefix from non-admin responses.
				m.CredentialPrefix = ""
				out = append(out, m)
			}
		}
		items = out
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": items})
}

func (s *Server) handleUpdateMember(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req struct {
		Paused           *bool    `json:"paused"`
		SharedCategories []string `json:"shared_categories"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.Paused != nil {
		if err := s.st.SetMemberPaused(ctx, id, *req.Paused); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	if req.SharedCategories != nil {
		if err := s.st.UpdateMemberPolicy(ctx, id, req.SharedCategories); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_member_updated", id, "", s.clientIP(r))
	m, err := s.st.GetFleetMember(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": m})
}

func (s *Server) handleRotateMember(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	ctx := r.Context()
	token, err := s.st.RotateMemberCredential(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_credential_rotated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"credential": token, "note": "Store this credential on the member. It will not be shown again."})
}

func (s *Server) handleRevokeMember(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	ctx := r.Context()
	if err := s.st.RevokeFleetMember(ctx, id); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_member_revoked", id, "retained history preserved", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "Member credential revoked immediately. Retained historical data on the master is preserved."})
}

func (s *Server) handleListBackfillJobs(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListBackfillJobs(r.Context(), r.URL.Query().Get("host"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": items})
}

func (s *Server) handleCreateBackfillJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostID     string   `json:"host_id"`
		FromTS     int64    `json:"from_ts"`
		ToTS       int64    `json:"to_ts"`
		Categories []string `json:"categories"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	hostID := req.HostID
	if hostID == "" {
		hostID = s.st.LocalHostID(ctx)
	}
	if hostID == "" || req.FromTS <= 0 || req.ToTS <= req.FromTS {
		writeError(w, http.StatusUnprocessableEntity, "host_id, from_ts and to_ts required")
		return
	}
	if req.ToTS-req.FromTS > 7*24*3600*1000+60000 {
		writeError(w, http.StatusUnprocessableEntity, "backfill is limited to the previous 7 days")
		return
	}
	if len(req.Categories) == 0 {
		req.Categories = model.DefaultSharedCategories
	}
	allowed, err := s.st.BackfillAllowedCategories(ctx, hostID, req.Categories)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if len(allowed) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "no requested categories are permitted for backfill (previously excluded categories are never uploaded automatically)")
		return
	}
	est := s.st.EstimateBackfillBytes(ctx, hostID, req.FromTS, req.ToTS, allowed)
	job := model.BackfillJob{HostID: hostID, FromTS: req.FromTS, ToTS: req.ToTS, Categories: allowed, EstimatedBytes: est}
	id, err := s.st.CreateBackfillJob(ctx, job)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	job.ID = id
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_backfill_created", id, fmt.Sprintf("bytes~%d", est), s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

func (s *Server) handleCancelBackfillJob(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if err := s.st.CancelBackfillJob(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOutboxStats(w http.ResponseWriter, r *http.Request) {
	stream := r.URL.Query().Get("stream")
	if stream == "" {
		stream = "fleet"
	}
	st, err := s.st.OutboxStats(r.Context(), stream)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// --- Member-side connect to master ---

type pendingEnrollment struct {
	EnrollmentID       string `json:"enrollment_id"`
	MasterURL          string `json:"master_url"`
	VerificationPhrase string `json:"verification_phrase"`
	CredentialEnc      string `json:"credential_enc"`
	PollSecretEnc      string `json:"poll_secret_enc"`
	CreatedAt          int64  `json:"created_at"`
}

func (s *Server) hasPendingEnrollment(ctx context.Context) bool {
	_, err := s.st.GetSetting(ctx, "fleet_pending_enrollment")
	return err == nil
}

func (s *Server) handleFleetConnect(w http.ResponseWriter, r *http.Request) {
	if s.box == nil {
		writeError(w, http.StatusInternalServerError, "secret key unavailable")
		return
	}
	var req struct {
		MasterURL      string `json:"master_url"`
		InvitationCode string `json:"invitation_code"`
		Name           string `json:"name"`
		Group          string `json:"group"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	masterURL := strings.TrimRight(strings.TrimSpace(req.MasterURL), "/")
	if masterURL == "" || strings.TrimSpace(req.InvitationCode) == "" {
		writeError(w, http.StatusUnprocessableEntity, "master_url and invitation_code required")
		return
	}
	// Prevent self-pairing.
	if masterURL == strings.TrimRight(s.cfg.BaseURL, "/") {
		// Loopback hostname differences are still self; compare installation
		// would require a request; reject exact base URL match.
		writeError(w, http.StatusUnprocessableEntity, "cannot pair an installation with itself")
		return
	}
	hostID := s.st.LocalHostID(ctx)
	instID := s.st.InstallationID(ctx)
	host, _ := s.st.GetHost(ctx, hostID)
	hostname := host.Hostname
	if req.Name == "" {
		req.Name = host.DisplayNameOr()
	}
	pe, err := fleet.Enroll(ctx, nil, masterURL, strings.TrimSpace(req.InvitationCode), instID, hostID, hostname, req.Name, strings.TrimSpace(req.Group), s.version, "full")
	if err != nil {
		writeError(w, http.StatusBadGateway, "enrollment failed: "+err.Error())
		return
	}
	credEnc, err := s.box.Encrypt(pe.Credential)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encrypt credential")
		return
	}
	pollEnc, err := s.box.Encrypt(pe.PollSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encrypt poll secret")
		return
	}
	pending := pendingEnrollment{EnrollmentID: pe.EnrollmentID, MasterURL: masterURL, VerificationPhrase: pe.VerificationPhrase,
		CredentialEnc: credEnc, PollSecretEnc: pollEnc, CreatedAt: time.Now().UTC().UnixMilli()}
	if err := s.st.SetJSONSetting(ctx, "fleet_pending_enrollment", pending); err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.SetSetting(ctx, store.SetMasterURL, masterURL)
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_connect_requested", pe.EnrollmentID, "no telemetry sent before approval", s.clientIP(r))
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "pending", "enrollment_id": pe.EnrollmentID,
		"verification_phrase": pe.VerificationPhrase, "master_url": masterURL,
		"note": "Confirm the verification phrase on the master before approving. No telemetry is sent until approved.",
	})
}

func (s *Server) handleFleetConnectStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var pending pendingEnrollment
	if err := s.st.GetJSONSetting(ctx, "fleet_pending_enrollment", &pending); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "none", "fleet_mode": s.st.FleetMode(ctx)})
		return
	}
	if s.box == nil {
		writeError(w, http.StatusInternalServerError, "secret key unavailable")
		return
	}
	pollSecret, err := s.box.Decrypt(pending.PollSecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "decrypt poll secret")
		return
	}
	status, phrase, err := fleet.PollEnrollment(ctx, nil, pending.MasterURL, pending.EnrollmentID, pollSecret)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending", "verification_phrase": pending.VerificationPhrase, "poll_error": err.Error()})
		return
	}
	if status == "approved" {
		cred, err := s.box.Decrypt(pending.CredentialEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "decrypt credential")
			return
		}
		credEnc, _ := s.box.Encrypt(cred)
		_ = s.st.SetSetting(ctx, store.SetMasterCredential, credEnc)
		_ = s.st.SetSetting(ctx, store.SetMasterURL, pending.MasterURL)
		_ = s.st.SetSetting(ctx, store.SetFleetMode, "member")
		cats, _ := json.Marshal(model.DefaultSharedCategories)
		_ = s.st.SetSetting(ctx, store.SetSharedCategories, string(cats))
		_ = s.st.DeleteSetting(ctx, "fleet_pending_enrollment")
		_ = s.st.AddAudit(ctx, "system", "fleet_connect_approved", pending.EnrollmentID, "member sync enabled", s.clientIP(r))
		writeJSON(w, http.StatusOK, map[string]any{"status": "approved", "fleet_mode": "member", "master_url": pending.MasterURL,
			"shared_categories": model.DefaultSharedCategories, "verification_phrase": phrase})
		return
	}
	if status == "rejected" || status == "cancelled" {
		_ = s.st.DeleteSetting(ctx, "fleet_pending_enrollment")
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "verification_phrase": phrase})
}

func (s *Server) handleFleetDisconnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = s.st.DeleteSetting(ctx, store.SetMasterCredential)
	_ = s.st.DeleteSetting(ctx, store.SetMasterURL)
	_ = s.st.DeleteSetting(ctx, store.SetMemberCredHash)
	_ = s.st.DeleteSetting(ctx, "fleet_pending_enrollment")
	_ = s.st.SetSetting(ctx, store.SetFleetMode, "standalone")
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "fleet_disconnected", "", "local history kept", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "Disconnected from master. Local history and settings are preserved."})
}

var _ = secure.HashToken
var _ = sort.SliceStable
