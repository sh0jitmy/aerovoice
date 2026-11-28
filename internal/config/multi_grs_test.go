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

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadGRSConfig_MultiStationAndSecurity(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "grs-multi.yaml")
	yamlContent := `
security:
  auth_token: "tok-123"
  enable_pprof: true
stations:
  - station_name: "GRS-Main"
    frequency: "118.100 MHz"
    sip_host: "127.0.0.1"
    sip_port: 5070
    rtp_host: "127.0.0.1"
    rtp_port: 20000
    web_host: "127.0.0.1"
    web_port: 8081
    sqi: 95
  - station_name: "GRS-Standby"
    frequency: "118.100 MHz"
    sip_host: "127.0.0.1"
    sip_port: 5071
    rtp_host: "127.0.0.1"
    rtp_port: 20010
    web_host: "127.0.0.1"
    web_port: 8083
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(yamlContent), 0o600))

	cfg, err := LoadGRSConfig(cfgPath)
	require.NoError(t, err)
	stations := cfg.StationConfigs()
	require.Len(t, stations, 2)
	assert.Equal(t, "GRS-Main", stations[0].StationName)
	assert.Equal(t, uint8(95), stations[0].SQI)
	assert.Equal(t, "GRS-Standby", stations[1].StationName)
	assert.Equal(t, uint8(100), stations[1].SQI) // Default normalized
	assert.Equal(t, "udp", stations[1].SIPTransport)
	assert.Equal(t, "tok-123", cfg.Security.AuthToken)
	assert.True(t, cfg.Security.EnablePprof)
}
