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
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/sh0jitmy/aerovoice/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMiddleware_BearerAndBasicAuth(t *testing.T) {
	t.Parallel()

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Disabled auth passes through
	hNoAuth := Middleware(config.SecurityConfig{}, okHandler)
	rec := httptest.NewRecorder()
	hNoAuth.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Token + Basic Auth enabled
	sec := config.SecurityConfig{
		AuthToken: "secret-token-123",
		BasicUser: "atc",
		BasicPass: "tower123",
	}
	hAuth := Middleware(sec, okHandler)

	// Missing credentials -> 401
	rec = httptest.NewRecorder()
	hAuth.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Valid Bearer token -> 200
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer secret-token-123")
	rec = httptest.NewRecorder()
	hAuth.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Valid query token -> 200
	req = httptest.NewRequest(http.MethodGet, "/?token=secret-token-123", nil)
	rec = httptest.NewRecorder()
	hAuth.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Valid Basic Auth -> 200
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("atc", "tower123")
	rec = httptest.NewRecorder()
	hAuth.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestOriginChecker(t *testing.T) {
	t.Parallel()

	check := NewOriginChecker([]string{"https://ops.example.aero"})

	reqLoopback := httptest.NewRequest(http.MethodGet, "/ws", nil)
	reqLoopback.Host = "127.0.0.1:8082"
	reqLoopback.Header.Set("Origin", "http://127.0.0.1:8082")
	assert.True(t, check(reqLoopback))

	reqAllowed := httptest.NewRequest(http.MethodGet, "/ws", nil)
	reqAllowed.Host = "10.0.0.1:8082"
	reqAllowed.Header.Set("Origin", "https://ops.example.aero")
	assert.True(t, check(reqAllowed))

	reqEvil := httptest.NewRequest(http.MethodGet, "/ws", nil)
	reqEvil.Host = "10.0.0.1:8082"
	reqEvil.Header.Set("Origin", "https://evil.example.com")
	assert.False(t, check(reqEvil))
}

func TestSafeFilePath(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	validTarget := filepath.Join(base, "sample.wav")

	resolved, err := SafeFilePath(base, validTarget)
	require.NoError(t, err)
	assert.Equal(t, validTarget, resolved)

	_, err = SafeFilePath(base, "/etc/passwd")
	assert.Error(t, err)
}

func TestRegisterLoopbackPprof(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	RegisterLoopbackPprof(mux)

	// Loopback client allowed (including Go 1.27 goroutineleak profile)
	reqLocal := httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutineleak?debug=1", nil)
	reqLocal.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, reqLocal)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Non-loopback client forbidden
	reqRemote := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	reqRemote.RemoteAddr = "192.168.1.50:54321"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, reqRemote)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}
