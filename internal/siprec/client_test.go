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

package siprec

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/media/codec"
	"github.com/sh0jitmy/aerovoice/internal/sip"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestBuildRecordingMetadataXMLAndMultipart(t *testing.T) {
	t.Parallel()

	metaXML, err := BuildRecordingMetadataXML(SessionInfo{
		SessionID:   "rec-sess-001",
		ChannelName: "TWR Main",
		Frequency:   "118.100 MHz",
		LocalURI:    "sip:vcs@127.0.0.1:5060",
		PeerURI:     "sip:radio@127.0.0.1:5070",
	})
	require.NoError(t, err)
	xmlStr := string(metaXML)
	assert.Contains(t, xmlStr, "urn:ietf:params:xml:ns:recording:1")
	assert.Contains(t, xmlStr, "rec-sess-001")
	assert.Contains(t, xmlStr, "118.100 MHz")

	sdpOffer, err := sip.BuildRadioSDP("127.0.0.1", 12000, codec.PayloadTypePCMA, 10)
	require.NoError(t, err)

	body := BuildMultipartInviteBody("test-boundary", sdpOffer, metaXML)
	bodyStr := string(body)
	assert.Contains(t, bodyStr, "Content-Type: application/sdp")
	assert.Contains(t, bodyStr, "Content-Type: application/rs-metadata+xml")
	assert.Contains(t, bodyStr, "--test-boundary--")
}

func TestSIPRECClient_StartAndStopSession(t *testing.T) {
	t.Parallel()

	srsPort := freeTCPPort(t)
	srcPort := freeTCPPort(t)

	var mu sync.Mutex
	var receivedBody string
	var byeReceived bool

	srsNode, err := sip.NewSIPNode(sip.SIPNodeConfig{
		Host:          "127.0.0.1",
		Port:          srsPort,
		Transport:     "tcp",
		UserAgentName: "Mock-SRS/1.0",
		OnInvite: func(caller, recipient, callID string, body []byte) ([]byte, error) {
			mu.Lock()
			receivedBody = string(body)
			mu.Unlock()
			return sip.BuildRadioSDP("127.0.0.1", 22000, codec.PayloadTypePCMA, 10)
		},
		OnBye: func(callID string) {
			mu.Lock()
			byeReceived = true
			mu.Unlock()
		},
	})
	require.NoError(t, err)
	defer func() { _ = srsNode.Close() }()

	srcNode, err := sip.NewSIPNode(sip.SIPNodeConfig{
		Host:          "127.0.0.1",
		Port:          srcPort,
		Transport:     "tcp",
		UserAgentName: "Test-SRC/1.0",
	})
	require.NoError(t, err)
	defer func() { _ = srcNode.Close() }()

	time.Sleep(50 * time.Millisecond)

	// RFC 7866 / RFC 3261 §18.1.1: multipart/mixed SIPREC INVITE uses TCP transport to avoid UDP MTU fragmentation
	client := NewClient(srcNode, "sip:srs@127.0.0.1:"+strconvItoa(srsPort)+";transport=tcp")
	sdpOffer, err := sip.BuildRadioSDP("127.0.0.1", 12002, codec.PayloadTypePCMA, 10)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err = client.StartSession(ctx, SessionInfo{
		SessionID:   "tx-twr-1",
		ChannelName: "TWR Main",
		Frequency:   "118.100 MHz",
		LocalURI:    "sip:vcs@127.0.0.1",
		PeerURI:     "sip:grs@127.0.0.1",
	}, sdpOffer)
	require.NoError(t, err)
	assert.Equal(t, 1, client.ActiveSessionCount())

	mu.Lock()
	assert.Contains(t, receivedBody, "application/rs-metadata+xml")
	assert.Contains(t, receivedBody, "tx-twr-1")
	mu.Unlock()

	require.NoError(t, client.StopSession(ctx, "tx-twr-1"))
	assert.Equal(t, 0, client.ActiveSessionCount())

	assert.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return byeReceived
	}, time.Second, 20*time.Millisecond)
}

func strconvItoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%10]
		n /= 10
	}
	return string(buf[i:])
}
