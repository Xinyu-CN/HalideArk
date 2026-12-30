package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/auth"
	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/service"
)

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbStatus := "ok"
	code := http.StatusOK
	if s.healthPing != nil {
		if err := s.healthPing(r.Context()); err != nil {
			dbStatus = "unreachable"
			code = http.StatusServiceUnavailable
		}
	}
	status := "ok"
	if code != http.StatusOK {
		status = "degraded"
	}
	writeJSON(w, code, map[string]string{
		"status":   status,
		"database": dbStatus,
		"version":  s.version,
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type authTokenResponse struct {
	AccessToken  string            `json:"access_token"`
	RefreshToken string            `json:"refresh_token"`
	TokenType    string            `json:"token_type"`
	ExpiresIn    int               `json:"expires_in"`
	User         *domain.AdminUser `json:"user"`
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	tokens, err := s.svc.Auth.Login(r.Context(), s.clientIP(r), req.Username, req.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	auth.SetAuthCookies(w, tokens.AccessToken, tokens.RefreshToken, s.tokens.AccessTTL(), s.tokens.RefreshTTL(), s.cfg.CookieSecure)
	writeJSON(w, http.StatusOK, authTokenResponse{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    tokens.ExpiresIn,
		User:         tokens.User,
	})
}

func (s *server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	rt := auth.ExtractRefreshToken(r, req.RefreshToken)
	tokens, err := s.svc.Auth.Refresh(r.Context(), rt)
	if err != nil {
		writeError(w, err)
		return
	}
	auth.SetAuthCookies(w, tokens.AccessToken, tokens.RefreshToken, s.tokens.AccessTTL(), s.tokens.RefreshTTL(), s.cfg.CookieSecure)
	writeJSON(w, http.StatusOK, authTokenResponse{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    tokens.ExpiresIn,
		User:         tokens.User,
	})
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}
	if err := s.svc.Auth.Logout(r.Context(), claims.UserID); err != nil {
		writeError(w, err)
		return
	}
	auth.ClearAuthCookies(w, s.cfg.CookieSecure)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}
	user, err := s.svc.Auth.CurrentUser(r.Context(), claims.UserID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

type endpointInput struct {
	Name           string              `json:"name"`
	DriverType     domain.EndpointType `json:"driver_type"`
	Config         map[string]any      `json:"config"`
	IsPublicEdge   *bool               `json:"is_public_edge"`
	IsDefaultWrite *bool               `json:"is_default_write"`
	IsEnabled      *bool               `json:"is_enabled"`
	ReadPriority   *int                `json:"read_priority"`
}

func (s *server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Storage.ListEndpoints(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreateEndpoint(w http.ResponseWriter, r *http.Request) {
	var req endpointInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	enabled := true
	if req.IsEnabled != nil {
		enabled = *req.IsEnabled
	}
	isPublicEdge := false
	if req.IsPublicEdge != nil {
		isPublicEdge = *req.IsPublicEdge
	}
	isDefaultWrite := false
	if req.IsDefaultWrite != nil {
		isDefaultWrite = *req.IsDefaultWrite
	}
	priority := 100
	if req.ReadPriority != nil {
		priority = *req.ReadPriority
	}
	ep, err := s.svc.Storage.CreateEndpoint(r.Context(), domain.StorageEndpoint{
		Name:           req.Name,
		DriverType:     req.DriverType,
		Config:         req.Config,
		IsPublicEdge:   isPublicEdge,
		IsDefaultWrite: isDefaultWrite,
		IsEnabled:      enabled,
		ReadPriority:   priority,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ep)
}

func (s *server) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	var req endpointInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	ep, err := s.svc.Storage.PatchEndpoint(r.Context(), service.EndpointPatchInput{
		ID:             chi.URLParam(r, "endpointId"),
		Name:           req.Name,
		DriverType:     req.DriverType,
		Config:         req.Config,
		IsPublicEdge:   req.IsPublicEdge,
		IsDefaultWrite: req.IsDefaultWrite,
		IsEnabled:      req.IsEnabled,
		ReadPriority:   req.ReadPriority,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ep)
}

func (s *server) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Storage.DeleteEndpoint(r.Context(), chi.URLParam(r, "endpointId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleTestEndpoint(w http.ResponseWriter, r *http.Request) {
	res, err := s.svc.Storage.TestEndpoint(r.Context(), chi.URLParam(r, "endpointId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type policyInput struct {
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	SyncEndpointIDs  []string `json:"sync_endpoint_ids"`
	AsyncEndpointIDs []string `json:"async_endpoint_ids"`
	IsDefault        bool     `json:"is_default"`
}

func (s *server) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Storage.ListPolicies(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var req policyInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	p, err := s.svc.Storage.CreatePolicy(r.Context(), domain.StoragePolicy{
		Name:             req.Name,
		Description:      req.Description,
		SyncEndpointIDs:  req.SyncEndpointIDs,
		AsyncEndpointIDs: req.AsyncEndpointIDs,
		IsDefault:        req.IsDefault,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *server) handleUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	var req policyInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	p, err := s.svc.Storage.UpdatePolicy(r.Context(), domain.StoragePolicy{
		ID:               chi.URLParam(r, "policyId"),
		Name:             req.Name,
		Description:      req.Description,
		SyncEndpointIDs:  req.SyncEndpointIDs,
		AsyncEndpointIDs: req.AsyncEndpointIDs,
		IsDefault:        req.IsDefault,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) handleDeletePolicy(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Storage.DeletePolicy(r.Context(), chi.URLParam(r, "policyId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleListAnomalies(w http.ResponseWriter, r *http.Request) {
	epID := queryOptionalString(r, "endpoint_id")
	var st *domain.ReplicaStatus
	if raw := queryOptionalString(r, "status"); raw != nil {
		v := domain.ReplicaStatus(*raw)
		st = &v
	}
	list, err := s.svc.Storage.ListAnomalies(r.Context(), epID, st)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) handleListScrubJobs(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.Storage.ListScrubJobs(r.Context(), 50)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type scrubTriggerRequest struct {
	JobType    domain.ScrubJobType `json:"job_type"`
	EndpointID *string             `json:"endpoint_id"`
	SampleRate float64             `json:"sample_rate"`
}

func (s *server) handleTriggerScrubJob(w http.ResponseWriter, r *http.Request) {
	var req scrubTriggerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	job, err := s.svc.Storage.TriggerScrub(r.Context(), service.ScrubTriggerInput{
		JobType:    req.JobType,
		EndpointID: req.EndpointID,
		SampleRate: req.SampleRate,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

type healRequest struct {
	ReplicaIDs []string `json:"replica_ids"`
	EndpointID *string  `json:"endpoint_id"`
}

func (s *server) handleTriggerHealJob(w http.ResponseWriter, r *http.Request) {
	var req healRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	job, err := s.svc.Storage.TriggerHeal(r.Context(), service.HealInput{
		ReplicaIDs: req.ReplicaIDs,
		EndpointID: req.EndpointID,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
