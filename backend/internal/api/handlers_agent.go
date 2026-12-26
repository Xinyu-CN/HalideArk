package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/service"
)

func (s *server) requireAgentAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := strings.TrimSpace(r.Header.Get("Authorization"))
		token := ""
		if strings.HasPrefix(strings.ToLower(hdr), "bearer ") {
			token = strings.TrimSpace(hdr[7:])
		}
		if token == "" {
			writeError(w, domain.ErrUnauthorized)
			return
		}
		if _, ok := s.svc.Agent.AuthenticateToken(r.Context(), token); !ok {
			writeError(w, domain.ErrUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) handleTriggerStorageScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prefix             string `json:"prefix"`
		UploadSource       string `json:"upload_source"`
		FlattenCameraDirs  bool   `json:"flatten_camera_dirs"`
		TriggerReplication *bool  `json:"trigger_replication"`
		OffloadCompute     bool   `json:"offload_compute"`
		MinAgeSeconds      *int   `json:"min_age_seconds"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	triggerRep := true
	if req.TriggerReplication != nil {
		triggerRep = *req.TriggerReplication
	}
	minAge := 15
	if req.MinAgeSeconds != nil {
		if *req.MinAgeSeconds < 0 {
			minAge = 0
		} else {
			minAge = *req.MinAgeSeconds
		}
	}
	job, err := s.svc.Scan.TriggerScan(r.Context(), service.TriggerScanInput{
		EndpointID:         chi.URLParam(r, "endpointId"),
		Prefix:             req.Prefix,
		UploadSource:       req.UploadSource,
		FlattenCameraDirs:  req.FlattenCameraDirs,
		TriggerReplication: triggerRep,
		OffloadCompute:     req.OffloadCompute,
		MinAgeSeconds:      minAge,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *server) handleListStorageScanJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.svc.Scan.ListJobs(r.Context(), queryInt(r, "limit", 30))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.svc.Agent.ListAgents(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *server) handleListAgentTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.svc.Agent.ListTokens(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *server) handleCreateAgentToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	issued, err := s.svc.Agent.IssueToken(r.Context(), req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, issued)
}

func (s *server) handleRevokeAgentToken(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Agent.RevokeToken(r.Context(), chi.URLParam(r, "tokenId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleAgentBootstrap(w http.ResponseWriter, r *http.Request) {
	res, err := s.svc.Agent.Bootstrap(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req domain.AgentNode
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	req.LastIP = s.clientIP(r)
	node, err := s.svc.Agent.Heartbeat(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *server) handleAgentPrecheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hashes []string `json:"hashes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	results, err := s.svc.Agent.Precheck(r.Context(), req.Hashes)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func readOptionalFormFile(r *http.Request, field string) []byte {
	f, _, err := r.FormFile(field)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil {
		return nil
	}
	return data
}

func (s *server) handleAgentIngestCommit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, domain.ErrBadRequest)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	rawManifest := r.FormValue("manifest")
	if strings.TrimSpace(rawManifest) == "" {
		writeError(w, errors.Join(domain.ErrBadRequest, errors.New("manifest field is required")))
		return
	}
	var manifest service.AgentIngestManifest
	if err := json.Unmarshal([]byte(rawManifest), &manifest); err != nil {
		writeError(w, errors.Join(domain.ErrBadRequest, errors.New("invalid manifest JSON")))
		return
	}
	manifest.ThumbWebP = readOptionalFormFile(r, "thumb_file")
	manifest.PreviewWebP = readOptionalFormFile(r, "preview_file")
	manifest.PosterPNG = readOptionalFormFile(r, "poster_file")

	asset, err := s.svc.Agent.IngestCommit(r.Context(), manifest)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}

func (s *server) handleAgentClaimTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AgentName string `json:"agent_name"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	payload, err := s.svc.Agent.ClaimTask(r.Context(), req.AgentName)
	if errors.Is(err, domain.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *server) handleAgentCompleteTask(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, domain.ErrBadRequest)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	var in service.AgentTaskCompleteInput
	if raw := r.FormValue("metadata"); strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			writeError(w, errors.Join(domain.ErrBadRequest, errors.New("invalid metadata JSON")))
			return
		}
	}
	in.TaskID = chi.URLParam(r, "taskId")
	in.ThumbWebP = readOptionalFormFile(r, "thumb_file")
	in.PreviewWebP = readOptionalFormFile(r, "preview_file")
	in.PosterPNG = readOptionalFormFile(r, "poster_file")
	task, err := s.svc.Agent.CompleteTask(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}
