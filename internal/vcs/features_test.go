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

package vcs

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/config"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/grs"
	"github.com/sh0jitmy/aerovoice/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func freePortUDP(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	require.NoError(t, err)
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port
}

func TestBSSSelector_HighestSQIWins(t *testing.T) {
	t.Parallel()

	bss := NewBSSSelector(200 * time.Millisecond)

	assert.True(t, bss.Update("grp-twr", "ch-a", true, 75))
	assert.Equal(t, "ch-a", bss.Winner("grp-twr"))

	// Stronger receiver takes over
	assert.True(t, bss.Update("grp-twr", "ch-b", true, 92))
	assert.False(t, bss.Update("grp-twr", "ch-a", true, 75))
	assert.Equal(t, "ch-b", bss.Winner("grp-twr"))

	// Winner drops squelch -> fallback to ch-a
	bss.ClearChannel("grp-twr", "ch-b")
	assert.Equal(t, "ch-a", bss.Winner("grp-twr"))
}

func TestVCS_FailoverCouplingIncomingCallAndMetrics(t *testing.T) {
	t.Parallel()

	// Start 2 GRS stations: Main and Standby
	mainSIP := freePortUDP(t)
	mainRTP := freePortUDP(t)
	stbySIP := freePortUDP(t)
	stbyRTP := freePortUDP(t)
	vcsSIP := freePortUDP(t)
	vcsRTP := freePortUDP(t)

	grsMain, err := grs.NewService(&config.GRSConfig{
		GRS: config.GRSStationConfig{
			SIPHost: "127.0.0.1", SIPPort: mainSIP,
			RTPHost: "127.0.0.1", RTPPort: mainRTP,
			StationName: "GRS-Main", Frequency: "118.100 MHz", DefaultPtime: 10, SQI: 95,
		},
	})
	require.NoError(t, err)
	defer func() { _ = grsMain.Close() }()

	grsStby, err := grs.NewService(&config.GRSConfig{
		GRS: config.GRSStationConfig{
			SIPHost: "127.0.0.1", SIPPort: stbySIP,
			RTPHost: "127.0.0.1", RTPPort: stbyRTP,
			StationName: "GRS-Standby", Frequency: "118.100 MHz", DefaultPtime: 10, SQI: 85,
		},
	})
	require.NoError(t, err)
	defer func() { _ = grsStby.Close() }()

	// Test GRS PTT Priority Arbitration directly
	ok, overridden := grsMain.EvaluatePTT(ed137.PTTNormal, 1)
	assert.True(t, ok)
	assert.False(t, overridden)

	// Equal priority from another controller is blocked
	ok, overridden = grsMain.EvaluatePTT(ed137.PTTNormal, 2)
	assert.False(t, ok)
	assert.False(t, overridden)

	// Emergency preempts Normal
	ok, overridden = grsMain.EvaluatePTT(ed137.PTTEmergency, 3)
	assert.True(t, ok)
	assert.True(t, overridden)
	grsSnap := grsMain.Snapshot()
	assert.Equal(t, uint64(1), grsSnap.PTTBlockedCount)
	assert.Equal(t, uint64(1), grsSnap.PTTOverrideCount)
	_, _ = grsMain.EvaluatePTT(ed137.PTTOff, 3)

	recDir := t.TempDir()
	rec, err := media.NewRecorder(recDir)
	require.NoError(t, err)

	vcsCfg := &config.VCSConfig{
		VCS: config.VCSCoreConfig{
			SIPHost: "127.0.0.1", SIPPort: vcsSIP,
			RTPHost: "127.0.0.1", RTPPortStart: vcsRTP,
			WebHost: "127.0.0.1", WebPort: 0,
			DefaultPtime: 10, DefaultJitterBufferMs: 20,
			R2SKeepAlivePeriodMs: 60, R2SKeepAliveMultiplier: 10,
		},
		Channels: []config.ChannelConfig{
			{
				ID:               "ch-1",
				Name:             "TWR Main",
				Frequency:        "118.100 MHz",
				GRSSIPURI:        fmt.Sprintf("sip:radio@127.0.0.1:%d", mainSIP),
				StandbyGRSSIPURI: fmt.Sprintf("sip:radio@127.0.0.1:%d", stbySIP),
				Role:             "Main",
				AutoFailover:     true,
				Ptime:            10,
				JitterBufferMs:   20,
			},
			{
				ID:             "ch-2",
				Name:           "APP Radar",
				Frequency:      "120.500 MHz",
				GRSSIPURI:      fmt.Sprintf("sip:radio@127.0.0.1:%d", stbySIP),
				Role:           "Main",
				Ptime:          10,
				JitterBufferMs: 20,
			},
		},
		Telephony: config.TelephonyConfig{
			RingTimeoutSeconds: 5,
		},
	}

	svc, err := NewVCSService(vcsCfg, rec)
	require.NoError(t, err)
	defer func() { _ = svc.Close() }()

	webSvr, err := NewWebServer(svc, rec, "127.0.0.1", 0)
	require.NoError(t, err)
	defer func() { _ = webSvr.Close() }()

	time.Sleep(50 * time.Millisecond)

	// 1. Offline embedded HTMX check
	w := httptest.NewRecorder()
	webSvr.server.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/htmx.min.js", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Greater(t, len(w.Body.Bytes()), 10000, "embedded htmx.min.js should be served directly")

	// 2. Connect channels & verify Live Capture + Coupling + Failover
	svc.StartLiveCapture()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	require.NoError(t, svc.ConnectChannel(ctx, "ch-1"))
	require.NoError(t, svc.ConnectChannel(ctx, "ch-2"))

	// Couple ch-1 and ch-2 -> starting PTT on ch-1 keys both
	require.NoError(t, svc.CoupleChannels("twr-app", []string{"ch-1", "ch-2"}))
	require.NoError(t, svc.StartPTT("ch-1", ed137.PTTPriority, 1))
	time.Sleep(80 * time.Millisecond)

	snaps := svc.ChannelSnapshots()
	assert.True(t, snaps[0].PTTActive)
	assert.True(t, snaps[1].PTTActive)
	require.NoError(t, svc.StopPTT("ch-1"))

	// Verify ED-137 Vol.4 JSON sidecar metadata reloads cleanly across restarts for both coupled channels
	reloadedRec, err := media.NewRecorder(recDir)
	require.NoError(t, err)
	reloadedList := reloadedRec.Recordings()
	require.Len(t, reloadedList, 2)
	freqs := []string{reloadedList[0].Frequency, reloadedList[1].Frequency}
	assert.Contains(t, freqs, "118.100 MHz")
	assert.Contains(t, freqs, "120.500 MHz")

	// Live capture must have captured SIP + RTP packets
	svc.StopLiveCapture()
	report, err := svc.AnalyzeLivePCAP()
	require.NoError(t, err)
	assert.Positive(t, report.TotalPackets)

	// Failover ch-1 from Main to Standby
	require.NoError(t, svc.FailoverChannel(ctx, "ch-1"))
	snaps = svc.ChannelSnapshots()
	assert.Equal(t, "Standby", snaps[0].ActiveRole)
	assert.Equal(t, uint64(1), snaps[0].FailoverCount)

	// 3. Incoming Telephony Call from GRS -> VCS Ringing -> Answer -> Hangup
	callDone := make(chan error, 1)
	go func() {
		callDone <- grsMain.CallVCS(fmt.Sprintf("sip:101@127.0.0.1:%d", vcsSIP))
	}()

	require.Eventually(t, func() bool {
		return svc.TelephonySnapshot().Ringing
	}, 3*time.Second, 20*time.Millisecond, "VCS should enter ringing state on incoming GRS call")

	require.NoError(t, svc.AnswerIncomingCall())
	require.NoError(t, <-callDone)
	assert.True(t, svc.TelephonySnapshot().Active)
	require.NoError(t, svc.HangupPhone(ctx))

	// 4. Prometheus /metrics endpoint
	mw := httptest.NewRecorder()
	webSvr.server.Handler.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, mw.Code)
	assert.Contains(t, mw.Body.String(), "aerovoice_vcs_channel_failovers_total")
	assert.Contains(t, mw.Body.String(), "aerovoice_go_goroutines")
}
