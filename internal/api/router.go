package api

import (
	"net/http"
)

type HTTPMetrics interface {
	ObserveHTTPRequest(path string, method string, status int)
}

func NewRouter(handlers *Handlers, metrics HTTPMetrics, metricsHandler http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", instrument("/healthz", metrics, handlers.Healthz))
	mux.HandleFunc("/v1/units/", instrument("/v1/units/{unit}/{operation}", metrics, handlers.Units))
	mux.HandleFunc("/v1/jobs/", instrument("/v1/jobs/{job_id}", metrics, handlers.JobByID))
	mux.HandleFunc("/v1/files/read", instrument("/v1/files/read", metrics, handlers.FilesRead))
	mux.HandleFunc("/v1/files/write", instrument("/v1/files/write", metrics, handlers.FilesWrite))

	if metricsHandler != nil {
		mux.Handle("/metrics", instrumentHandler("/metrics", metrics, metricsHandler))
	}
	return mux
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func instrument(path string, metrics HTTPMetrics, next http.HandlerFunc) http.HandlerFunc {
	if metrics == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next(rw, r)
		metrics.ObserveHTTPRequest(path, r.Method, rw.status)
	}
}

func instrumentHandler(path string, metrics HTTPMetrics, next http.Handler) http.Handler {
	if metrics == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		metrics.ObserveHTTPRequest(path, r.Method, rw.status)
	})
}
