package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"time"

	"github.com/rthaines211/local-comic-server/store"
)

// recordDevice notes which client made each request. It wraps the mux inside
// RequireAuth, so only authenticated requests are recorded.
func (s *Server) recordDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// kosyncPublic routes pass RequireAuth without credentials.
		if s.Store != nil && r.Method != http.MethodOptions && r.URL.Path != "/healthz" && !kosyncPublic(r) {
			s.touchSeen(r)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) touchSeen(r *http.Request) {
	clip := func(s string) string { return s[:min(len(s), 128)] }
	ua := clip(r.UserAgent())
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	id := clip(r.Header.Get("X-Device-ID"))
	if id == "" {
		sum := sha256.Sum256([]byte(ua + " " + host))
		id = "ua:" + hex.EncodeToString(sum[:])[:16]
	}
	name := clip(r.Header.Get("X-Device-Name"))
	if name == "" {
		name = ua
	}
	now := time.Now()
	// ponytail: per-process throttle; a restart just writes once more
	if last, ok := s.seenWrites.Load(id); ok && now.Sub(last.(time.Time)) < time.Minute {
		return
	}
	s.seenWrites.Store(id, now)
	d := store.SeenDevice{ID: id, Name: name, UserAgent: ua, IP: host, FirstSeen: now, LastSeen: now}
	write := func() { _ = s.Store.TouchDevice(d) }
	if s.deviceGo != nil {
		s.deviceGo(write)
		return
	}
	go write()
}

// HandleSeenDevices lists clients seen recently, newest first.
func (s *Server) HandleSeenDevices(w http.ResponseWriter, r *http.Request) {
	ds, err := s.Store.ListSeenDevices()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"devices": ds})
}
