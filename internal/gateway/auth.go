package gateway

import (
	"net/http"
	"strings"
)

// clientFor resolves the caller's gateway API key to a logical client name
// used for rate limiting, cost caps and metric labels. Returns "" if the key
// is missing or not recognized.
func (g *Gateway) clientFor(r *http.Request) (clientName string, ok bool) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return "", false
	}
	key := strings.TrimPrefix(auth, "Bearer ")
	if key == "" {
		return "", false
	}
	name, found := g.cfg.Auth.Keys[key]
	if !found {
		return "", false
	}
	return name, true
}
