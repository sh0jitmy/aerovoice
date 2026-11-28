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

package ed137

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRadioHeaderExtension_ED137CExtendedFeatures(t *testing.T) {
	t.Parallel()

	orig := &RadioHeaderExtension{
		PTTType: PTTPriority,
		Squelch: true,
		PTTID:   7,
		SQI:     88,
		SCT:     true,
		PTTMute: true,
		AdditionalFeatures: []AdditionalFeature{
			{Type: FeatureBSS, Value: []byte{88, 0x01}},
			{Type: FeatureCLIMAX, Value: []byte{0x00, 0x10}},
		},
	}

	full := orig.EncodeFullExtension()
	assert.Equal(t, 0, len(full)%4, "RFC 3550 header extension must be 32-bit word aligned")

	decoded, err := DecodeFullExtension(full)
	require.NoError(t, err)
	assert.Equal(t, orig.PTTType, decoded.PTTType)
	assert.Equal(t, orig.Squelch, decoded.Squelch)
	assert.Equal(t, orig.PTTID, decoded.PTTID)
	assert.Equal(t, orig.SQI, decoded.SQI)
	assert.True(t, decoded.SCT)
	assert.True(t, decoded.PTTMute)
	require.Len(t, decoded.AdditionalFeatures, 2)
	assert.Equal(t, FeatureBSS, decoded.AdditionalFeatures[0].Type)
	assert.Equal(t, []byte{88, 0x01}, decoded.AdditionalFeatures[0].Value)
	assert.Equal(t, FeatureCLIMAX, decoded.AdditionalFeatures[1].Type)
}

func TestPTTType_PriorityRankAndR2SKeepalive(t *testing.T) {
	t.Parallel()

	assert.Greater(t, PTTEmergency.PriorityRank(), PTTPriority.PriorityRank())
	assert.Greater(t, PTTPriority.PriorityRank(), PTTNormal.PriorityRank())
	assert.Greater(t, PTTNormal.PriorityRank(), PTTTest.PriorityRank())
	assert.Greater(t, PTTTest.PriorityRank(), PTTOff.PriorityRank())
	assert.Equal(t, "Test", PTTTest.String())

	r2s := &RadioHeaderExtension{PTTType: PTTOff, Squelch: false, SQI: 100}
	assert.True(t, r2s.IsR2SKeepalive(0))
	assert.False(t, r2s.IsR2SKeepalive(80))

	active := &RadioHeaderExtension{PTTType: PTTNormal, Squelch: false}
	assert.False(t, active.IsR2SKeepalive(0))
}
