// Copyright 2026 [Copyright Holder]
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// Author: [YOUR_NAME]

package security

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/sh0jitmy/aerovoice/internal/config"
)

// Middleware enforces optional Bearer Token or HTTP Basic authentication.
// When neither AuthToken nor BasicUser/BasicPass is configured, requests pass through untouched.
func Middleware(cfg config.SecurityConfig, next http.Handler) http.Handler {
	tokenEnabled := cfg.AuthToken != ""
	basicEnabled := cfg.BasicUser != "" && cfg.BasicPass != ""
	if !tokenEnabled && !basicEnabled {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tokenEnabled {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				got := strings.TrimPrefix(auth, "Bearer ")
				if subtle.ConstantTimeCompare([]byte(got), []byte(cfg.AuthToken)) == 1 {
					next.ServeHTTP(w, r)
					return
				}
			}
			// Also allow token query param for WebSocket / <audio> elements
			if q := r.URL.Query().Get("token"); q != "" &&
				subtle.ConstantTimeCompare([]byte(q), []byte(cfg.AuthToken)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}

		if basicEnabled {
			user, pass, ok := r.BasicAuth()
			if ok &&
				subtle.ConstantTimeCompare([]byte(user), []byte(cfg.BasicUser)) == 1 &&
				subtle.ConstantTimeCompare([]byte(pass), []byte(cfg.BasicPass)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}

		w.Header().Set("WWW-Authenticate", `Basic realm="Aerovoice"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	})
}

// NewOriginChecker returns a WebSocket CheckOrigin function allowing same-origin,
// loopback hosts (localhost, 127.0.0.1, ::1), and explicitly configured allowed origins.
func NewOriginChecker(allowedOrigins []string) func(r *http.Request) bool {
	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // Non-browser clients
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		// Allow same host
		if strings.EqualFold(u.Host, r.Host) {
			return true
		}
		// Allow loopback origins for local testbench operation
		hostOnly := u.Hostname()
		if hostOnly == "localhost" || hostOnly == "127.0.0.1" || hostOnly == "::1" {
			return true
		}
		for _, allowed := range allowedOrigins {
			if allowed == "*" || strings.EqualFold(allowed, origin) || strings.EqualFold(allowed, u.Host) {
				return true
			}
		}
		return false
	}
}

// SafeFilePath verifies that requestedPath resolves cleanly inside baseDir to prevent path traversal.
func SafeFilePath(baseDir, requestedPath string) (string, error) {
	absBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		return "", fmt.Errorf("invalid base directory: %w", err)
	}
	cleanReq := filepath.Clean(requestedPath)
	var absTarget string
	if filepath.IsAbs(cleanReq) {
		absTarget = cleanReq
	} else {
		// Support both paths relative to working dir (e.g., data/recordings/foo.wav) and relative to baseDir
		cand, absErr := filepath.Abs(cleanReq)
		if absErr != nil {
			return "", fmt.Errorf("invalid file path: %w", absErr)
		}
		if strings.HasPrefix(cand, absBase+string(filepath.Separator)) || cand == absBase {
			absTarget = cand
		} else {
			absTarget = filepath.Join(absBase, filepath.Base(cleanReq))
		}
	}

	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path escapes allowed directory")
	}
	return absTarget, nil
}

// IsLoopbackRemote reports whether the HTTP request originates from a loopback IP address.
func IsLoopbackRemote(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// RegisterLoopbackPprof registers net/http/pprof endpoints (including Go 1.27's goroutineleak profile)
// strictly gated to loopback client connections (127.0.0.1 / ::1).
func RegisterLoopbackPprof(mux *http.ServeMux) {
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !IsLoopbackRemote(r) {
				http.Error(w, "Forbidden: pprof is restricted to loopback", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/debug/pprof/", guard(pprof.Index))
	mux.HandleFunc("/debug/pprof/cmdline", guard(pprof.Cmdline))
	mux.HandleFunc("/debug/pprof/profile", guard(pprof.Profile))
	mux.HandleFunc("/debug/pprof/symbol", guard(pprof.Symbol))
	mux.HandleFunc("/debug/pprof/trace", guard(pprof.Trace))
	mux.HandleFunc("/debug/pprof/goroutineleak", guard(func(w http.ResponseWriter, r *http.Request) {
		pprof.Handler("goroutineleak").ServeHTTP(w, r)
	}))
}
