package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func checkProtocol(w http.ResponseWriter, r *http.Request, batchVersion int) bool {
	pv := batchVersion
	if h := r.Header.Get("X-BlackBox-Protocol"); h != "" {
		if n, err := strconv.Atoi(h); err == nil {
			pv = n
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid X-BlackBox-Protocol header", "server_protocol": model.ProtocolVersion})
			return false
		}
	}
	if pv != 0 && pv != model.ProtocolVersion {
		writeJSON(w, http.StatusUpgradeRequired, map[string]any{
			"error": "protocol version mismatch", "server_protocol": model.ProtocolVersion, "client_protocol": pv,
			"action": "upgrade the member/recorder or the master so both use the same BlackBox protocol version",
		})
		return false
	}
	return true
}

func (s *Server) handleFleetEnrollBegin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.st.FleetMode(ctx) != "master" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "this installation is not a fleet master", "action": "enable master mode under Settings > Fleet"})
		return
	}
	if !checkProtocol(w, r, model.ProtocolVersion) {
		return
	}
	var req fleet.EnrollRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	enr, err := s.st.BeginEnrollment(ctx, store.EnrollmentBeginRequest{
		InvitationCode: req.InvitationCode, InstallationID: req.InstallationID, HostID: req.HostID,
		Hostname: req.Hostname, Name: req.Name, ProposedGroup: req.ProposedGroup,
		Fingerprint: req.Fingerprint, PollSecretHash: req.PollSecretHash,
		CredentialHash: req.CredentialHash, CredentialPrefix: req.CredentialPrefix,
		MemberKind: req.MemberKind, MemberVersion: req.MemberVersion,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrForbidden):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "action": "request a new invitation; invitations expire after 10 minutes and are single-use"})
		case errors.Is(err, store.ErrConflict):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, store.ErrValidation):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeStoreError(w, err)
		}
		return
	}
	_ = s.st.AddAudit(ctx, "fleet-enroll", "fleet_enrollment_requested", enr.ID, "host="+enr.HostID, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": enr.ID, "status": enr.Status, "verification_phrase": enr.VerificationPhrase,
		"protocol_version": model.ProtocolVersion, "expires_in_seconds": 600,
	})
}

func (s *Server) handleFleetEnrollPoll(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	tok := bearerToken(r)
	if tok == "" {
		writeError(w, http.StatusUnauthorized, "poll secret required")
		return
	}
	enr, err := s.st.GetEnrollmentByPoll(r.Context(), id, hashToken(tok))
	if err != nil {
		writeError(w, http.StatusNotFound, "enrollment not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": enr.ID, "status": enr.Status, "verification_phrase": enr.VerificationPhrase,
		"protocol_version": model.ProtocolVersion,
	})
}

func hashToken(tok string) string {
	return secure.HashToken(tok)
}

func (s *Server) authenticateMember(w http.ResponseWriter, r *http.Request) (model.FleetMember, bool) {
	tok := bearerToken(r)
	if tok == "" {
		writeError(w, http.StatusUnauthorized, "member credential required")
		return model.FleetMember{}, false
	}
	m, err := s.st.FindFleetMemberByCredential(r.Context(), tok)
	if err != nil {
		if found, revoked := s.st.MemberTokenState(r.Context(), tok); found && revoked {
			writeError(w, http.StatusUnauthorized, "credential revoked")
			return model.FleetMember{}, false
		}
		writeError(w, http.StatusUnauthorized, "invalid member credential or enrollment not approved")
		return model.FleetMember{}, false
	}
	if !checkProtocol(w, r, model.ProtocolVersion) {
		return model.FleetMember{}, false
	}
	return m, true
}

func (s *Server) handleFleetBatchIngest(w http.ResponseWriter, r *http.Request) {
	m, ok := s.authenticateMember(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var batch model.Batch
	if !decodeJSON(w, r, &batch) {
		return
	}
	if !checkProtocol(w, r, batch.Version) {
		return
	}
	if err := batch.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	now := time.Now().UTC().UnixMilli()
	// Master-authoritative pause: acknowledge without persisting observations.
	if m.Paused {
		_ = s.st.TouchMemberSeen(ctx, m.ID, now)
		writeJSON(w, http.StatusOK, model.BatchAck{OK: true, Seq: batch.Seq, Received: now})
		return
	}
	allowed := map[string]bool{}
	for _, c := range m.SharedCategories {
		allowed[c] = true
	}
	if len(allowed) == 0 {
		for _, c := range model.DefaultSharedCategories {
			allowed[c] = true
		}
	}
	res, err := s.st.Ingest(ctx, store.IngestRequest{
		SourceID: "member:" + m.ID, HostID: m.HostID, Batch: batch, Allowed: allowed,
		Kind: m.MemberKind, UpdateLiveness: true, AllowHostCreate: false,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "batch_id": batch.ID, "seq": batch.Seq})
		case errors.Is(err, store.ErrValidation):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, store.ErrForbidden):
			writeError(w, http.StatusForbidden, err.Error())
		default:
			writeStoreError(w, err)
		}
		return
	}
	_ = s.st.TouchMemberSync(ctx, m.ID, now)
	// Approximate one-way clock offset: master receive time minus sender time.
	if batch.SentAt > 0 && !res.Duplicate {
		offset := now - batch.SentAt
		_ = s.st.UpdateFleetMemberClock(ctx, m.ID, m.HostID, offset)
	}
	ack := model.BatchAck{OK: true, HostID: m.HostID, Seq: batch.Seq, Received: res.ReceivedAt, Duplicate: res.Duplicate}
	if res.Duplicate {
		ack.Received = now
	}
	writeJSON(w, http.StatusOK, ack)
}

func (s *Server) handleFleetHeartbeat(w http.ResponseWriter, r *http.Request) {
	m, ok := s.authenticateMember(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var hb struct {
		SentAt   int64  `json:"sent_at"`
		Version  string `json:"version"`
		Hostname string `json:"hostname"`
	}
	if !decodeJSON(w, r, &hb) {
		return
	}
	now := time.Now().UTC().UnixMilli()
	_ = s.st.TouchHeartbeat(ctx, m.HostID, now)
	_ = s.st.TouchMemberSeen(ctx, m.ID, now)
	offset := int64(0)
	if hb.SentAt > 0 && hb.SentAt < now+60_000 {
		offset = now - hb.SentAt
		_ = s.st.UpdateFleetMemberClock(ctx, m.ID, m.HostID, offset)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "server_time": now, "clock_offset_ms": offset,
		"paused": m.Paused, "shared_categories": m.SharedCategories,
		"protocol_version": model.ProtocolVersion, "master_version": s.version,
		"clock_note": "one-way estimate; network latency is included and timestamps are never rewritten",
	})
}

func (s *Server) handleFleetConfig(w http.ResponseWriter, r *http.Request) {
	m, ok := s.authenticateMember(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, fleet.MemberConfig{
		Paused: m.Paused, Revoked: false, SharedCategories: m.SharedCategories, HostID: m.HostID,
		MasterTime: time.Now().UTC().UnixMilli(), ProtocolVersion: model.ProtocolVersion, MasterVersion: s.version,
	})
}

func (s *Server) handleRecorderBatchIngest(w http.ResponseWriter, r *http.Request) {
	tok := bearerToken(r)
	if tok == "" {
		writeError(w, http.StatusUnauthorized, "recorder token required")
		return
	}
	ctx := r.Context()
	hostID, sourceID, _, err := s.st.FindRecorderSourceByToken(ctx, tok)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or revoked recorder token")
		return
	}
	var batch model.Batch
	if !decodeJSON(w, r, &batch) {
		return
	}
	if !checkProtocol(w, r, batch.Version) {
		return
	}
	if err := batch.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	res, err := s.st.Ingest(ctx, store.IngestRequest{
		SourceID: "recorder:" + sourceID, HostID: hostID, Batch: batch, Allowed: nil,
		Kind: "independent", UpdateLiveness: true, AllowHostCreate: false,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "batch_id": batch.ID, "seq": batch.Seq})
		case errors.Is(err, store.ErrValidation):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeStoreError(w, err)
		}
		return
	}
	s.st.TouchRecorderSource(ctx, sourceID)
	writeJSON(w, http.StatusOK, model.BatchAck{OK: true, Seq: batch.Seq, Received: res.ReceivedAt, Duplicate: res.Duplicate})
}

var _ = json.Marshal
