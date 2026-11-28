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

package conformance

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/config"
	"github.com/sh0jitmy/aerovoice/internal/grs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunSuite_AgainstGRSEmulator(t *testing.T) {
	t.Parallel()

	sipPort, err := allocateFreeUDPPort("127.0.0.1")
	require.NoError(t, err)
	rtpPort, err := allocateFreeUDPPort("127.0.0.1")
	require.NoError(t, err)

	grsSvc, err := grs.NewService(&config.GRSConfig{
		GRS: config.GRSStationConfig{
			SIPHost:      "127.0.0.1",
			SIPPort:      sipPort,
			RTPHost:      "127.0.0.1",
			RTPPort:      rtpPort,
			StationName:  "Conformance-GRS",
			Frequency:    "118.100 MHz",
			DefaultPtime: 10,
			AudioSource:  "tone_1khz",
		},
	})
	require.NoError(t, err)
	defer func() { _ = grsSvc.Close() }()

	time.Sleep(50 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	report, err := RunSuite(ctx, Config{
		TargetURI: fmt.Sprintf("sip:radio@127.0.0.1:%d", sipPort),
		LocalHost: "127.0.0.1",
		Ptime:     10,
		Timeout:   3 * time.Second,
	})
	require.NoError(t, err)
	assert.Equal(t, 5, report.Total)
	assert.Equal(t, 5, report.Passed)
	assert.Equal(t, 0, report.Failed)

	var junitBuf bytes.Buffer
	require.NoError(t, WriteJUnitXML(&junitBuf, report))
	assert.Contains(t, junitBuf.String(), "EUROCAE ED-137C Conformance Suite")
	assert.Contains(t, junitBuf.String(), "SIP_OPTIONS_SUPERVISION")

	var jsonBuf bytes.Buffer
	require.NoError(t, WriteJSON(&jsonBuf, report))
	assert.Contains(t, jsonBuf.String(), "RTP_R2S_KEEPALIVE")
}
