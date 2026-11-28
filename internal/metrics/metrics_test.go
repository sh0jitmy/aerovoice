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

package metrics

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWriteVCSAndGRSMetrics(t *testing.T) {
	t.Parallel()

	var vcsBuf bytes.Buffer
	WriteVCSMetrics(&vcsBuf, VCSSnapshot{
		Channels: []VCSChannelMetric{
			{
				ID:                "ch-twr",
				Name:              "TWR Main",
				Frequency:         "118.100 MHz",
				ActiveRole:        "Main",
				Connected:         true,
				PTTActive:         true,
				BSSSelected:       true,
				SQI:               95,
				RxJitterMs:        1.25,
				LossRatePct:       0.5,
				RxPackets:         100,
				TxPackets:         50,
				JitterDroppedLate: 2,
				FailoverCount:     1,
			},
		},
		Supervision: []SupervisionMetric{
			{TargetURI: "sip:radio@127.0.0.1:5070", Online: true, RTTMs: 0.85, CheckCount: 10, FailCount: 0},
		},
		TelephonyActive: true,
		RecordingsCount: 4,
		LiveCapturePkts: 25,
	})
	vcsOut := vcsBuf.String()
	assert.Contains(t, vcsOut, "aerovoice_go_goroutines")
	assert.Contains(t, vcsOut, "aerovoice_vcs_channels_total 1")
	assert.Contains(t, vcsOut, `aerovoice_vcs_channel_sqi{channel="ch-twr",frequency="118.100 MHz",role="Main"} 95`)
	assert.Contains(t, vcsOut, "aerovoice_vcs_channel_failovers_total")
	assert.Contains(t, vcsOut, "aerovoice_vcs_supervision_online")

	var grsBuf bytes.Buffer
	WriteGRSMetrics(&grsBuf, GRSSnapshot{
		StationName:       "GRS-TWR",
		Frequency:         "118.100 MHz",
		SessionConnected:  true,
		RxPTTActive:       true,
		TxSQUActive:       false,
		RxJitterMs:        0.9,
		PacketsReceived:   42,
		JitterDroppedLate: 1,
		PTTBlockedCount:   3,
		PTTOverrideCount:  1,
	})
	grsOut := grsBuf.String()
	assert.Contains(t, grsOut, `aerovoice_grs_session_connected{station="GRS-TWR",frequency="118.100 MHz"} 1`)
	assert.Contains(t, grsOut, "aerovoice_grs_ptt_blocked_total")
	assert.Contains(t, grsOut, "aerovoice_grs_ptt_override_total")
}
