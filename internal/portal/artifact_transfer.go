package portal

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const transferTimeout = 5 * time.Minute

// Apply transfer limits at registration so each route is matched exactly once.
func artifactTransfer(next http.HandlerFunc, bodyLimit int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		deadline := time.Now().Add(transferTimeout)
		responseDeadline := deadline
		if bodyLimit > 0 {
			if err := controller.SetReadDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
				http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
				return
			}
			responseDeadline = deadline.Add(10 * time.Second)
			ctx, cancel := context.WithDeadline(r.Context(), deadline)
			defer cancel()
			r = r.WithContext(ctx)
			r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		}
		if err := controller.SetWriteDeadline(responseDeadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *handler) acquireArtifactWrite(w http.ResponseWriter) bool {
	select {
	case p.artifactWrites <- struct{}{}:
		return true
	default:
		http.Error(w, "Too many concurrent artifact writes", http.StatusServiceUnavailable)
		return false
	}
}
