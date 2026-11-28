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

package sip

import (
	"testing"

	"github.com/sh0jitmy/aerovoice/internal/media/codec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildAndParseED137SDP_FullAttributesAndSRTP(t *testing.T) {
	t.Parallel()

	raw, err := BuildED137SDP("127.0.0.1", 15000, codec.PayloadTypePCMA, 20, RadioSDPOptions{
		SessionType:            "Radio",
		TxRxMode:               "Rx",
		BSSMethod:              "C/N",
		R2SKeepAlivePeriod:     250,
		R2SKeepAliveMultiplier: 8,
		FrequencyID:            "118.100",
		SigTime:                2,
		SRTP:                   true,
	})
	require.NoError(t, err)

	sdpStr := string(raw)
	assert.Contains(t, sdpStr, "RTP/SAVP")
	assert.Contains(t, sdpStr, "a=type:Radio")
	assert.Contains(t, sdpStr, "a=txrxmode:Rx")
	assert.Contains(t, sdpStr, "a=bss:C/N")
	assert.Contains(t, sdpStr, "a=R2S-KeepAlivePeriod:250")
	assert.Contains(t, sdpStr, "a=R2S-KeepAliveMultiplier:8")
	assert.Contains(t, sdpStr, "a=fid:118.100")
	assert.Contains(t, sdpStr, "a=crypto:")

	parsed, err := ParseRadioSDP(raw)
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1", parsed.IP)
	assert.Equal(t, 15000, parsed.Port)
	assert.Equal(t, 20, parsed.Ptime)
	assert.Equal(t, "Radio", parsed.SessionType)
	assert.Equal(t, "Rx", parsed.TxRxMode)
	assert.Equal(t, "C/N", parsed.BSSMethod)
	assert.Equal(t, 250, parsed.R2SKeepAlivePeriod)
	assert.Equal(t, 8, parsed.R2SKeepAliveMultiplier)
	assert.Equal(t, "118.100", parsed.FrequencyID)
	assert.Equal(t, 2, parsed.SigTime)
	assert.True(t, parsed.SRTP)
	assert.NotEmpty(t, parsed.SRTPCrypto)
}

func TestSIPNode_TLSMissingCertError(t *testing.T) {
	t.Parallel()

	_, err := NewSIPNode(SIPNodeConfig{
		Host:      "127.0.0.1",
		Port:      0,
		Transport: "tls",
	})
	assert.Error(t, err)
}
