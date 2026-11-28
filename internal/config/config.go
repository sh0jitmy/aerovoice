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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// SecurityConfig controls optional HTTP auth, WebSocket origin checks, and diagnostics.
type SecurityConfig struct {
	AuthToken      string   `yaml:"auth_token" json:"auth_token"`
	BasicUser      string   `yaml:"basic_user" json:"basic_user"`
	BasicPass      string   `yaml:"basic_pass" json:"basic_pass"`
	AllowedOrigins []string `yaml:"allowed_origins" json:"allowed_origins"`
	EnablePprof    bool     `yaml:"enable_pprof" json:"enable_pprof"`
}

// VCSConfig represents configuration for the VCS application.
type VCSConfig struct {
	VCS       VCSCoreConfig   `yaml:"vcs"`
	Channels  []ChannelConfig `yaml:"channels"`
	Telephony TelephonyConfig `yaml:"telephony"`
	Recording RecordingConfig `yaml:"recording"`
	Security  SecurityConfig  `yaml:"security"`

	mu sync.RWMutex
}

// VCSCoreConfig represents network and general VCS parameters.
type VCSCoreConfig struct {
	SIPHost                string `yaml:"sip_host"`
	SIPPort                int    `yaml:"sip_port"`
	SIPTransport           string `yaml:"sip_transport"` // udp (default), tcp, tls
	TLSCertFile            string `yaml:"tls_cert_file"`
	TLSKeyFile             string `yaml:"tls_key_file"`
	SRTPEnabled            bool   `yaml:"srtp_enabled"`
	RTPHost                string `yaml:"rtp_host"`
	RTPPortStart           int    `yaml:"rtp_port_start"`
	WebHost                string `yaml:"web_host"`
	WebPort                int    `yaml:"web_port"`
	DefaultPtime           int    `yaml:"default_ptime"`
	DefaultJitterBufferMs  int    `yaml:"default_jitter_buffer_ms"`
	R2SKeepAlivePeriodMs   int    `yaml:"r2s_keepalive_period_ms"`
	R2SKeepAliveMultiplier int    `yaml:"r2s_keepalive_multiplier"`
	TxTimeoutSeconds       int    `yaml:"tx_timeout_seconds"` // Stuck-Mic protection (0 = disabled)
}

// ChannelConfig represents a radio channel configuration.
type ChannelConfig struct {
	ID               string `yaml:"id" json:"id"`
	Name             string `yaml:"name" json:"name"`
	Frequency        string `yaml:"frequency" json:"frequency"`
	GRSSIPURI        string `yaml:"grs_sip_uri" json:"grs_sip_uri"`
	StandbyGRSSIPURI string `yaml:"standby_grs_sip_uri" json:"standby_grs_sip_uri"`
	Role             string `yaml:"role" json:"role"`
	BSSGroup         string `yaml:"bss_group" json:"bss_group"`
	AutoFailover     bool   `yaml:"auto_failover" json:"auto_failover"`
	TxRxMode         string `yaml:"txrx_mode" json:"txrx_mode"` // TxRx, Rx, Tx
	Ptime            int    `yaml:"ptime" json:"ptime"`
	JitterBufferMs   int    `yaml:"jitter_buffer_ms" json:"jitter_buffer_ms"`
	TxTimeoutSeconds int    `yaml:"tx_timeout_seconds" json:"tx_timeout_seconds"`
}

// TelephonyConfig holds Direct Access (DA) configurations.
type TelephonyConfig struct {
	AutoAnswer         bool                 `yaml:"auto_answer" json:"auto_answer"`
	RingTimeoutSeconds int                  `yaml:"ring_timeout_seconds" json:"ring_timeout_seconds"`
	DirectAccess       []DirectAccessConfig `yaml:"direct_access" json:"direct_access"`
}

// DirectAccessConfig represents a speed dial contact.
type DirectAccessConfig struct {
	ID           string `yaml:"id" json:"id"`
	Name         string `yaml:"name" json:"name"`
	TargetSIPURI string `yaml:"target_sip_uri" json:"target_sip_uri"`
}

// RecordingConfig represents limits and retention governance for audio recordings.
type RecordingConfig struct {
	MaxRecordings      int    `yaml:"max_recordings" json:"max_recordings"`
	MaxDurationSeconds int    `yaml:"max_duration_seconds" json:"max_duration_seconds"`
	SIPRECSRSURI       string `yaml:"siprec_srs_uri" json:"siprec_srs_uri"`
}

// GRSConfig represents configuration for the GRS emulator.
type GRSConfig struct {
	GRS      GRSStationConfig   `yaml:"grs"`
	Stations []GRSStationConfig `yaml:"stations"` // Optional multi-station mode
	Security SecurityConfig     `yaml:"security"`
}

// GRSStationConfig represents settings for a GRS emulator instance.
type GRSStationConfig struct {
	SIPHost          string              `yaml:"sip_host"`
	SIPPort          int                 `yaml:"sip_port"`
	SIPTransport     string              `yaml:"sip_transport"`
	TLSCertFile      string              `yaml:"tls_cert_file"`
	TLSKeyFile       string              `yaml:"tls_key_file"`
	SRTPEnabled      bool                `yaml:"srtp_enabled"`
	RTPHost          string              `yaml:"rtp_host"`
	RTPPort          int                 `yaml:"rtp_port"`
	WebHost          string              `yaml:"web_host"`
	WebPort          int                 `yaml:"web_port"`
	StationName      string              `yaml:"station_name"`
	Frequency        string              `yaml:"frequency"`
	DefaultPtime     int                 `yaml:"default_ptime"`
	LoopbackEcho     bool                `yaml:"loopback_echo"`
	AudioSource      string              `yaml:"audio_source"`
	VCSSIPURI        string              `yaml:"vcs_sip_uri" json:"vcs_sip_uri"`
	SQI              uint8               `yaml:"sqi" json:"sqi"`
	TxTimeoutSeconds int                 `yaml:"tx_timeout_seconds" json:"tx_timeout_seconds"`
	Impairment       GRSImpairmentConfig `yaml:"impairment"`
	Telephone        GRSTelephoneConfig  `yaml:"telephone"`
}

// GRSImpairmentConfig holds simulated network impairment values.
type GRSImpairmentConfig struct {
	JitterMs    int `yaml:"jitter_ms" json:"jitter_ms"`
	LossPercent int `yaml:"loss_percent" json:"loss_percent"`
}

// GRSTelephoneConfig holds GRS telephone responder settings.
type GRSTelephoneConfig struct {
	AutoAnswer     bool   `yaml:"auto_answer" json:"auto_answer"`
	AutoAnswerMode string `yaml:"auto_answer_mode" json:"auto_answer_mode"`
}

func envString(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if val := os.Getenv(key); val != "" {
		var n int
		if _, err := fmt.Sscanf(val, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if val := strings.TrimSpace(strings.ToLower(os.Getenv(key))); val != "" {
		return val == "true" || val == "1" || val == "yes"
	}
	return fallback
}

// LoadVCSConfig loads VCS configuration from a YAML file.
func LoadVCSConfig(path string) (*VCSConfig, error) {
	cleanPath := filepath.Clean(path)
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read VCS config file %s: %w", cleanPath, err)
	}

	var cfg VCSConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal VCS config: %w", err)
	}

	// Environment variable overrides
	cfg.VCS.SIPHost = envString("AEROVOICE_VCS_SIP_HOST", cfg.VCS.SIPHost)
	cfg.VCS.SIPPort = envInt("AEROVOICE_VCS_SIP_PORT", cfg.VCS.SIPPort)
	cfg.VCS.SIPTransport = envString("AEROVOICE_VCS_SIP_TRANSPORT", cfg.VCS.SIPTransport)
	cfg.VCS.RTPHost = envString("AEROVOICE_VCS_RTP_HOST", cfg.VCS.RTPHost)
	cfg.VCS.RTPPortStart = envInt("AEROVOICE_VCS_RTP_PORT_START", cfg.VCS.RTPPortStart)
	cfg.VCS.WebHost = envString("AEROVOICE_VCS_WEB_HOST", cfg.VCS.WebHost)
	cfg.VCS.WebPort = envInt("AEROVOICE_VCS_WEB_PORT", cfg.VCS.WebPort)
	cfg.Security.AuthToken = envString("AEROVOICE_AUTH_TOKEN", cfg.Security.AuthToken)
	cfg.Security.BasicUser = envString("AEROVOICE_BASIC_USER", cfg.Security.BasicUser)
	cfg.Security.BasicPass = envString("AEROVOICE_BASIC_PASS", cfg.Security.BasicPass)
	cfg.Security.EnablePprof = envBool("AEROVOICE_ENABLE_PPROF", cfg.Security.EnablePprof)
	cfg.Recording.SIPRECSRSURI = envString("AEROVOICE_SIPREC_SRS_URI", cfg.Recording.SIPRECSRSURI)

	if cfg.VCS.SIPTransport == "" {
		cfg.VCS.SIPTransport = "udp"
	}
	if cfg.VCS.DefaultPtime == 0 {
		cfg.VCS.DefaultPtime = 10
	}
	if cfg.VCS.DefaultJitterBufferMs == 0 {
		cfg.VCS.DefaultJitterBufferMs = 40
	}
	if cfg.Telephony.RingTimeoutSeconds <= 0 {
		cfg.Telephony.RingTimeoutSeconds = 15
	}

	// Recording limits & governance (Defaults: 100 recordings, 300s/5min; Hard limits: 1000 recordings, 1800s/30min)
	cfg.Recording.MaxRecordings = envInt("AEROVOICE_VCS_REC_MAX_RECORDINGS", cfg.Recording.MaxRecordings)
	cfg.Recording.MaxDurationSeconds = envInt("AEROVOICE_VCS_REC_MAX_DURATION_SECONDS", cfg.Recording.MaxDurationSeconds)

	if cfg.Recording.MaxRecordings <= 0 {
		cfg.Recording.MaxRecordings = 100
	} else if cfg.Recording.MaxRecordings > 1000 {
		cfg.Recording.MaxRecordings = 1000
	}

	if cfg.Recording.MaxDurationSeconds <= 0 {
		cfg.Recording.MaxDurationSeconds = 300 // 5 minutes
	} else if cfg.Recording.MaxDurationSeconds > 1800 {
		cfg.Recording.MaxDurationSeconds = 1800 // 30 minutes
	}

	return &cfg, nil
}

func normalizeGRSStation(st *GRSStationConfig) {
	if st.SIPTransport == "" {
		st.SIPTransport = "udp"
	}
	if st.VCSSIPURI == "" {
		st.VCSSIPURI = "sip:101@127.0.0.1:5060"
	}
	if st.DefaultPtime == 0 {
		st.DefaultPtime = 10
	}
	if st.AudioSource == "" {
		st.AudioSource = "pilot_voice"
	}
	if st.SQI == 0 {
		st.SQI = 100
	}
}

// LoadGRSConfig loads GRS configuration from a YAML file.
func LoadGRSConfig(path string) (*GRSConfig, error) {
	cleanPath := filepath.Clean(path)
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read GRS config file %s: %w", cleanPath, err)
	}

	var cfg GRSConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal GRS config: %w", err)
	}

	// Environment variable overrides
	cfg.GRS.SIPHost = envString("AEROVOICE_GRS_SIP_HOST", cfg.GRS.SIPHost)
	cfg.GRS.SIPPort = envInt("AEROVOICE_GRS_SIP_PORT", cfg.GRS.SIPPort)
	cfg.GRS.SIPTransport = envString("AEROVOICE_GRS_SIP_TRANSPORT", cfg.GRS.SIPTransport)
	cfg.GRS.RTPHost = envString("AEROVOICE_GRS_RTP_HOST", cfg.GRS.RTPHost)
	cfg.GRS.RTPPort = envInt("AEROVOICE_GRS_RTP_PORT", cfg.GRS.RTPPort)
	cfg.GRS.WebHost = envString("AEROVOICE_GRS_WEB_HOST", cfg.GRS.WebHost)
	cfg.GRS.WebPort = envInt("AEROVOICE_GRS_WEB_PORT", cfg.GRS.WebPort)
	cfg.GRS.VCSSIPURI = envString("AEROVOICE_GRS_VCS_SIP_URI", cfg.GRS.VCSSIPURI)
	cfg.Security.AuthToken = envString("AEROVOICE_AUTH_TOKEN", cfg.Security.AuthToken)
	cfg.Security.BasicUser = envString("AEROVOICE_BASIC_USER", cfg.Security.BasicUser)
	cfg.Security.BasicPass = envString("AEROVOICE_BASIC_PASS", cfg.Security.BasicPass)
	cfg.Security.EnablePprof = envBool("AEROVOICE_ENABLE_PPROF", cfg.Security.EnablePprof)

	normalizeGRSStation(&cfg.GRS)
	for i := range cfg.Stations {
		normalizeGRSStation(&cfg.Stations[i])
	}

	return &cfg, nil
}

// StationConfigs returns all configured GRS stations (multi-station list if configured, otherwise single GRS).
func (c *GRSConfig) StationConfigs() []GRSStationConfig {
	if len(c.Stations) > 0 {
		out := make([]GRSStationConfig, len(c.Stations))
		copy(out, c.Stations)
		return out
	}
	return []GRSStationConfig{c.GRS}
}

// UpdateChannelURI updates the target GRS SIP URI for a channel dynamically.
func (c *VCSConfig) UpdateChannelURI(channelID, newURI string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.Channels {
		if c.Channels[i].ID == channelID {
			c.Channels[i].GRSSIPURI = newURI
			return true
		}
	}
	return false
}

// AddChannel adds a new channel dynamically.
func (c *VCSConfig) AddChannel(ch ChannelConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ch.Ptime == 0 {
		ch.Ptime = c.VCS.DefaultPtime
	}
	if ch.JitterBufferMs == 0 {
		ch.JitterBufferMs = c.VCS.DefaultJitterBufferMs
	}
	c.Channels = append(c.Channels, ch)
}

// ChannelList returns a copy of the channel list.
func (c *VCSConfig) ChannelList() []ChannelConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()

	result := make([]ChannelConfig, len(c.Channels))
	copy(result, c.Channels)
	return result
}

// Core returns a copy of the VCS core configuration.
func (c *VCSConfig) Core() VCSCoreConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.VCS
}

// TelephonySettings returns a copy of the telephony configuration.
func (c *VCSConfig) TelephonySettings() TelephonyConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Telephony
}

// RecordingSettings returns a copy of the recording configuration.
func (c *VCSConfig) RecordingSettings() RecordingConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Recording
}

// SecuritySettings returns a copy of the security configuration.
func (c *VCSConfig) SecuritySettings() SecurityConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Security
}
