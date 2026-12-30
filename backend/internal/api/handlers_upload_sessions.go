package api

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/service"
)

func (s *server) handleInitUploadSession(w http.ResponseWriter, r *http.Request) {
	var req service.InitUploadSessionInput
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	status, resumed, err := s.svc.Upload.InitUploadSession(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	code := http.StatusCreated
	if resumed {
		code = http.StatusOK
	}
	writeJSON(w, code, status)
}

func (s *server) handleGetUploadSession(w http.ResponseWriter, r *http.Request) {
	status, err := s.svc.Upload.GetUploadSession(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *server) handlePutUploadSessionPart(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, (64<<20)+4096)
	defer r.Body.Close()
	partNumber, err := strconv.Atoi(chi.URLParam(r, "partNumber"))
	if err != nil || partNumber < 0 {
		writeError(w, domain.ErrBadRequest)
		return
	}
	res, err := s.svc.Upload.PutUploadSessionPart(r.Context(), chi.URLParam(r, "sessionId"), partNumber, r.Body)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *server) handleCompleteUploadSession(w http.ResponseWriter, r *http.Request) {
	asset, err := s.svc.Upload.CompleteUploadSession(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}
