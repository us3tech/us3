// Package api puts a REST interface over the service. It serves the command
// line and scripts — there's exactly one way to submit jobs, and it goes
// through the process that also holds the connections. The pages are
// internal/pumpwerk/web's.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/source"
)

type server struct {
	d     *daemon.Service
	store *state.Store
	token func() string
	log   *slog.Logger
}

func New(d *daemon.Service, store *state.Store, token func() string, log *slog.Logger) http.Handler {
	s := &server{d: d, store: store, token: token, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/jobs", s.list)
	mux.HandleFunc("POST /api/jobs", s.create)
	mux.HandleFunc("GET /api/jobs/{id}", s.get)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.cancel)
	mux.HandleFunc("POST /api/jobs/{id}/retry", s.retry)
	mux.HandleFunc("POST /api/pause", s.pause)
	mux.HandleFunc("POST /api/resume", s.resume)
	mux.HandleFunc("GET /metrics", s.metrics)
	return s.checkToken(mux)
}

// checkToken only lets through whoever knows the token. The comparison runs
// in constant time — otherwise the response time would betray how many
// characters matched.
func (s *server) checkToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.token()
		sent := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
		if token == "" || subtle.ConstantTimeCompare([]byte(sent), []byte(token)) != 1 {
			// Deliberately without a hint about what was wrong.
			s.respondError(w, http.StatusUnauthorized, i18n.T("not authorized"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) respondJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.log.Error("response not writable", "error", err)
	}
}

func (s *server) respondError(w http.ResponseWriter, code int, text string) {
	s.respondJSON(w, code, map[string]string{"error": text})
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	s.respondJSON(w, http.StatusOK, s.d.Status())
}

// pause holds every upload at its next article (docs/pumpwerk-header-design.md
// §1). A failed save is a 500, though the pause holds: the caller learns a
// restart would forget it.
func (s *server) pause(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Pause(); err != nil {
		s.respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) resume(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Continue(); err != nil {
		s.respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	all, err := s.store.All()
	if err != nil {
		s.respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if all == nil {
		all = []*state.Job{} // so JSON returns [] and not null
	}
	s.respondJSON(w, http.StatusOK, all)
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Source string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&request); err != nil {
		s.respondError(w, http.StatusBadRequest, i18n.Tf("request not readable: %v", err))
		return
	}
	if request.Source == "" {
		s.respondError(w, http.StatusBadRequest, i18n.T("source is missing"))
		return
	}
	a, err := s.d.Enqueue(request.Source)
	if err != nil {
		// Whatever fails here is due to the request: missing file, wrong
		// extension, a directory instead of a file.
		s.respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.respondJSON(w, http.StatusCreated, a)
}

func (s *server) get(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.Read(r.PathValue("id"))
	if err != nil {
		s.respondError(w, http.StatusNotFound, err.Error())
		return
	}
	response := JobWithProgress{Job: *a}
	if a.NSeg > 0 {
		if bits, err := s.store.Bitmap(a); err == nil {
			response.SegmentsDone, _ = bits.Count(source.Segment)
			response.PAR2Done, _ = bits.Count(source.PAR2)
			bits.Close()
		}
	}
	s.respondJSON(w, http.StatusOK, response)
}

// retry puts a job that has ended back into the queue. Its progress is in
// the bitmap, so only what's missing goes out again.
func (s *server) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.d.Retry(id); err != nil {
		s.respondError(w, http.StatusNotFound, err.Error())
		return
	}
	a, err := s.store.Read(id)
	if err != nil {
		s.respondError(w, http.StatusNotFound, err.Error())
		return
	}
	s.respondJSON(w, http.StatusOK, a)
}

func (s *server) cancel(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Cancel(r.PathValue("id")); err != nil {
		s.respondError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
