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
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/channel"
	"github.com/sh0jitmy/aerovoice/internal/config"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/media"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
	"github.com/sh0jitmy/aerovoice/internal/metrics"
	"github.com/sh0jitmy/aerovoice/internal/pcap"
	"github.com/sh0jitmy/aerovoice/internal/sip"
	"github.com/sh0jitmy/aerovoice/internal/siprec"
)

// AudioBroadcaster sends real-time audio samples and events to attached UI clients.
type AudioBroadcaster interface {
	BroadcastAudio(channelID string, pcmSamples []int16, isRx bool)
	BroadcastEvent(eventType string, data any)
}

// ChannelStateSnapshot holds serializable state of a radio channel for UI rendering.
type ChannelStateSnapshot struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Frequency         string  `json:"frequency"`
	GRSSIPURI         string  `json:"grs_sip_uri"`
	StandbyGRSSIPURI  string  `json:"standby_grs_sip_uri,omitempty"`
	ActiveURI         string  `json:"active_uri"`
	Role              string  `json:"role"`
	ActiveRole        string  `json:"active_role"`
	BSSGroup          string  `json:"bss_group,omitempty"`
	BSSSelected       bool    `json:"bss_selected"`
	CoupledGroup      string  `json:"coupled_group,omitempty"`
	Ptime             int     `json:"ptime"`
	JitterBufferMs    int     `json:"jitter_buffer_ms"`
	State             string  `json:"state"`
	PTTActive         bool    `json:"ptt_active"`
	PTTType           string  `json:"ptt_type"`
	SQUActive         bool    `json:"squ_active"`
	SQI               uint8   `json:"sqi"`
	RxJitterMs        float64 `json:"rx_jitter_ms"`
	TxJitterMs        float64 `json:"tx_jitter_ms"`
	RxPackets         uint64  `json:"rx_packets"`
	TxPackets         uint64  `json:"tx_packets"`
	LostPackets       uint64  `json:"lost_packets"`
	LossRatePct       float64 `json:"loss_rate_pct"`
	JitterDroppedLate uint64  `json:"jitter_dropped_late"`
	R2SKeepalivesRx   uint64  `json:"r2s_keepalives_rx"`
	R2SKeepalivesTx   uint64  `json:"r2s_keepalives_tx"`
	FailoverCount     uint64  `json:"failover_count"`
	Volume            int     `json:"volume"`
}

// TelephonyStateSnapshot holds serializable state of telephony subsystem for UI.
type TelephonyStateSnapshot struct {
	Active         bool    `json:"active"`
	Ringing        bool    `json:"ringing"`
	IncomingCaller string  `json:"incoming_caller,omitempty"`
	IncomingCallID string  `json:"incoming_call_id,omitempty"`
	Target         string  `json:"target"`
	State          string  `json:"state"` // "idle", "ringing", "calling", "connected"
	Mode           string  `json:"mode"`  // "normal", "tone", "echo", "speech", "incoming"
	DurationS      float64 `json:"duration_s"`
	RxJitterMs     float64 `json:"rx_jitter_ms"`
	TxJitterMs     float64 `json:"tx_jitter_ms"`
}

// SupervisionStatus holds health information for a monitored GRS node.
type SupervisionStatus struct {
	TargetURI  string        `json:"target_uri"`
	Status     string        `json:"status"` // "online", "degraded", "offline"
	RTT        time.Duration `json:"rtt"`
	RTTMs      float64       `json:"rtt_ms"`
	LastCheck  time.Time     `json:"last_check"`
	CheckCount uint64        `json:"check_count"`
	FailCount  uint64        `json:"fail_count"`
}

// RadioChannel manages the operational state and media sessions for one radio channel.
type RadioChannel struct {
	mu            sync.RWMutex
	cfg           config.ChannelConfig
	activeURI     string
	activeRole    string
	failoverCount uint64
	fsm           *channel.ChannelFSM
	rtpSession    *media.RTPSession
	activeCall    *sip.ActiveCall
	volume        int
	rxRecID       string
	txRecID       string
	lastSQI       uint8
	lastSQU       bool
	bssSelected   bool
	lastRxTime    time.Time
	pttStartTime  time.Time
	pttType       ed137.PTTType
	micBuffer     []int16
	voicePlayer   *media.VoicePromptPlayer
	txSource      string // "voice", "mic", "tone"
}

type pendingIncomingCall struct {
	callID     string
	caller     string
	sdpOffer   []byte
	decisionCh chan bool
}

// PhoneCallState tracks an ongoing or ringing telephony call.
type PhoneCallState struct {
	mu          sync.RWMutex
	active      bool
	incoming    *pendingIncomingCall
	callID      string
	targetURI   string
	mode        string // "normal", "tone", "echo", "speech", "incoming"
	startTime   time.Time
	activeCall  *sip.ActiveCall
	rtpSession  *media.RTPSession
	recID       string
	echoBuffer  [][]int16
	micBuffer   []int16
	voicePlayer *media.VoicePromptPlayer
}

// LogEntry represents a real-time protocol communication event in VCS.
type LogEntry struct {
	Timestamp string `json:"timestamp"`
	Protocol  string `json:"protocol"`  // "SIP", "ED-137", "RTP", "SYS"
	Direction string `json:"direction"` // "TX", "RX", "INT"
	Level     string `json:"level"`     // "INFO", "WARN", "ERROR", "DEBUG"
	Message   string `json:"message"`
}

// VCSService coordinates radio channels, telephony, recording, supervision, BSS, failover, coupling, and UI streaming.
type VCSService struct {
	mu            sync.RWMutex
	cfg           *config.VCSConfig
	recorder      *media.Recorder
	sipNode       *sip.SIPNode
	siprecClient  *siprec.Client
	liveCapture   *pcap.LiveCapture
	bssSelector   *BSSSelector
	channels      map[string]*RadioChannel
	coupledGroups map[string][]string // groupID -> []channelID
	phone         *PhoneCallState
	supervision   map[string]*SupervisionStatus
	broadcaster   AudioBroadcaster
	nextRTPPort   int32
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	logsMu        sync.RWMutex
	logs          []LogEntry
	maxLogs       int
	logListeners  map[chan LogEntry]struct{}
}

// NewVCSService initializes the VCS service with provided config and audio recorder.
func NewVCSService(cfg *config.VCSConfig, recorder *media.Recorder) (*VCSService, error) {
	ctx, cancel := context.WithCancel(context.Background())

	vcsCore := cfg.Core()
	liveCap := pcap.NewLiveCapture(5000)

	svc := &VCSService{
		cfg:           cfg,
		recorder:      recorder,
		liveCapture:   liveCap,
		bssSelector:   NewBSSSelector(150 * time.Millisecond),
		channels:      make(map[string]*RadioChannel),
		coupledGroups: make(map[string][]string),
		phone: &PhoneCallState{
			mode:        "normal",
			voicePlayer: media.NewVoicePromptPlayer(media.TelephonyVoiceSamples(), true),
		},
		supervision: make(map[string]*SupervisionStatus),
		//nolint:gosec // G115: port fits in int32
		nextRTPPort:  int32(vcsCore.RTPPortStart),
		ctx:          ctx,
		cancel:       cancel,
		maxLogs:      300,
		logListeners: make(map[chan LogEntry]struct{}),
	}

	sipNode, err := sip.NewSIPNode(sip.SIPNodeConfig{
		Host:          vcsCore.SIPHost,
		Port:          vcsCore.SIPPort,
		Transport:     vcsCore.SIPTransport,
		TLSCertFile:   vcsCore.TLSCertFile,
		TLSKeyFile:    vcsCore.TLSKeyFile,
		UserAgentName: "Aerovoice-VCS/1.0",
		WG67Version:   ed137.WG67VersionRadio,
		SendRinging:   true,
		OnInvite:      svc.handleIncomingPhoneInvite,
		OnBye:         svc.handleIncomingPhoneBye,
		OnRawSIP:      liveCap.RecordUDP,
	})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create VCS SIP node: %w", err)
	}
	svc.sipNode = sipNode

	if srsURI := cfg.RecordingSettings().SIPRECSRSURI; srsURI != "" {
		svc.siprecClient = siprec.NewClient(sipNode, srsURI)
	}

	svc.LogEvent("SYS", "INT", "INFO", fmt.Sprintf("VCS Service initialized (SIP %s:%d/%s, RTP base %d)", vcsCore.SIPHost, vcsCore.SIPPort, sipNode.Transport(), vcsCore.RTPPortStart))

	for _, chCfg := range cfg.ChannelList() {
		role := chCfg.Role
		if role == "" {
			role = "Main"
		}
		ch := &RadioChannel{
			cfg:         chCfg,
			activeURI:   chCfg.GRSSIPURI,
			activeRole:  role,
			fsm:         channel.NewChannelFSM(chCfg.ID),
			volume:      80,
			voicePlayer: media.NewVoicePromptPlayer(media.ControllerVoiceSamples(), true),
			txSource:    "voice",
		}
		svc.channels[chCfg.ID] = ch

		// Register primary & standby GRS URIs for supervision
		if chCfg.GRSSIPURI != "" {
			svc.supervision[chCfg.GRSSIPURI] = &SupervisionStatus{
				TargetURI: chCfg.GRSSIPURI,
				Status:    "unknown",
			}
		}
		if chCfg.StandbyGRSSIPURI != "" {
			svc.supervision[chCfg.StandbyGRSSIPURI] = &SupervisionStatus{
				TargetURI: chCfg.StandbyGRSSIPURI,
				Status:    "unknown",
			}
		}
	}

	// Register telephony targets for supervision as well
	for _, da := range cfg.TelephonySettings().DirectAccess {
		if da.TargetSIPURI != "" {
			svc.supervision[da.TargetSIPURI] = &SupervisionStatus{
				TargetURI: da.TargetSIPURI,
				Status:    "unknown",
			}
		}
	}

	// Start background workers
	svc.wg.Add(2)
	go svc.supervisionLoop()
	go svc.squelchWatchdogLoop()

	return svc, nil
}

// Config returns the underlying VCS configuration.
func (s *VCSService) Config() *config.VCSConfig {
	return s.cfg
}

// StartLiveCapture begins recording live SIP/RTP packets into the in-memory PCAP ring buffer.
func (s *VCSService) StartLiveCapture() {
	s.liveCapture.Start()
	s.LogEvent("SYS", "INT", "INFO", "Live PCAP capture started")
}

// StopLiveCapture stops live PCAP packet recording.
func (s *VCSService) StopLiveCapture() {
	s.liveCapture.Stop()
	st := s.liveCapture.Status()
	s.LogEvent("SYS", "INT", "INFO", fmt.Sprintf("Live PCAP capture stopped (%d packets buffered)", st.PacketCount))
}

// LiveCaptureStatus returns current live PCAP capture status.
func (s *VCSService) LiveCaptureStatus() pcap.LiveCaptureStatus {
	return s.liveCapture.Status()
}

// ExportLivePCAP exports buffered live capture frames as a Wireshark-compatible PCAP binary.
func (s *VCSService) ExportLivePCAP() ([]byte, error) {
	return s.liveCapture.ExportPCAP()
}

// AnalyzeLivePCAP runs the Pure Go PCAP analyzer directly against the live capture ring buffer.
func (s *VCSService) AnalyzeLivePCAP() (*pcap.AnalysisReport, error) {
	data, err := s.liveCapture.ExportPCAP()
	if err != nil {
		return nil, err
	}
	return pcap.AnalyzePCAP(strings.NewReader(string(data)), fmt.Sprintf("live-capture-%s.pcap", time.Now().Format("150405")))
}

// LogEvent appends a protocol event and broadcasts it to active subscribers.
func (s *VCSService) LogEvent(proto, dir, level, msg string) {
	entry := LogEntry{
		Timestamp: time.Now().Format("15:04:05.000"),
		Protocol:  proto,
		Direction: dir,
		Level:     level,
		Message:   msg,
	}

	s.logsMu.Lock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > s.maxLogs {
		s.logs = s.logs[len(s.logs)-s.maxLogs:]
	}
	listeners := make([]chan LogEntry, 0, len(s.logListeners))
	for ch := range s.logListeners {
		listeners = append(listeners, ch)
	}
	s.logsMu.Unlock()

	for _, ch := range listeners {
		select {
		case ch <- entry:
		default:
		}
	}
	slog.Debug("vcs_comm_log", "proto", proto, "dir", dir, "level", level, "msg", msg)
}

// RecentLogs returns up to limit recent log entries.
func (s *VCSService) RecentLogs(limit int) []LogEntry {
	s.logsMu.RLock()
	defer s.logsMu.RUnlock()
	if limit <= 0 || limit > len(s.logs) {
		limit = len(s.logs)
	}
	out := make([]LogEntry, limit)
	copy(out, s.logs[len(s.logs)-limit:])
	return out
}

// ClearLogs resets the in-memory log buffer.
func (s *VCSService) ClearLogs() {
	s.logsMu.Lock()
	s.logs = make([]LogEntry, 0, s.maxLogs)
	s.logsMu.Unlock()
	s.LogEvent("SYS", "INT", "INFO", "Communication logs cleared by user")
}

// SubscribeLogs returns a channel that receives real-time log events and an unsubscribe function.
func (s *VCSService) SubscribeLogs() (chan LogEntry, func()) {
	ch := make(chan LogEntry, 100)
	s.logsMu.Lock()
	s.logListeners[ch] = struct{}{}
	s.logsMu.Unlock()

	unsubscribe := func() {
		s.logsMu.Lock()
		delete(s.logListeners, ch)
		s.logsMu.Unlock()
		close(ch)
	}
	return ch, unsubscribe
}

// SetBroadcaster attaches the UI broadcaster (WebSocket hub).
func (s *VCSService) SetBroadcaster(b AudioBroadcaster) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broadcaster = b
}

func (s *VCSService) allocateRTPPort() int {
	return int(atomic.AddInt32(&s.nextRTPPort, 2))
}

// CoupleChannels creates or updates a frequency coupling group so PTT keys all coupled channels simultaneously.
func (s *VCSService) CoupleChannels(groupID string, channelIDs []string) error {
	if groupID == "" || len(channelIDs) < 2 {
		return fmt.Errorf("coupling requires a group ID and at least 2 channels")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range channelIDs {
		if _, ok := s.channels[id]; !ok {
			return fmt.Errorf("unknown channel in coupling group: %s", id)
		}
	}
	copied := make([]string, len(channelIDs))
	copy(copied, channelIDs)
	s.coupledGroups[groupID] = copied
	s.LogEvent("ED-137", "INT", "INFO", fmt.Sprintf("Frequency coupling group '%s' enabled: %s", groupID, strings.Join(copied, ", ")))
	return nil
}

// UncoupleChannels removes a frequency coupling group.
func (s *VCSService) UncoupleChannels(groupID string) {
	s.mu.Lock()
	delete(s.coupledGroups, groupID)
	s.mu.Unlock()
	s.LogEvent("ED-137", "INT", "INFO", fmt.Sprintf("Frequency coupling group '%s' disabled", groupID))
}

// CoupledGroups returns a copy of all active coupling groups.
func (s *VCSService) CoupledGroups() map[string][]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string][]string, len(s.coupledGroups))
	for k, v := range s.coupledGroups {
		c := make([]string, len(v))
		copy(c, v)
		out[k] = c
	}
	return out
}

func (s *VCSService) coupledPeers(channelID string) (string, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for grp, ids := range s.coupledGroups {
		for _, id := range ids {
			if id == channelID {
				peers := make([]string, 0, len(ids)-1)
				for _, peer := range ids {
					if peer != channelID {
						peers = append(peers, peer)
					}
				}
				return grp, peers
			}
		}
	}
	return "", nil
}

// ConnectChannel establishes SIP dialog and RTP stream with the channel's active GRS endpoint.
func (s *VCSService) ConnectChannel(ctx context.Context, channelID string) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	defer ch.mu.Unlock()

	st := ch.fsm.State()
	if st == channel.StateConnected || st == channel.StateTransmitting || st == channel.StateReceiving {
		return nil // Already connected
	}

	if err := ch.fsm.TransitionToConnecting(); err != nil {
		return fmt.Errorf("FSM transition failed: %w", err)
	}

	targetURI := ch.activeURI
	if targetURI == "" {
		targetURI = ch.cfg.GRSSIPURI
		ch.activeURI = targetURI
	}

	localRTPPort := s.allocateRTPPort()
	vcsCore := s.cfg.Core()

	sdpOffer, err := sip.BuildED137SDP(vcsCore.RTPHost, localRTPPort, codec.PayloadTypePCMA, ch.cfg.Ptime, sip.RadioSDPOptions{
		SessionType:            "Radio",
		TxRxMode:               ch.cfg.TxRxMode,
		BSSMethod:              "RSSI",
		R2SKeepAlivePeriod:     vcsCore.R2SKeepAlivePeriodMs,
		R2SKeepAliveMultiplier: vcsCore.R2SKeepAliveMultiplier,
		FrequencyID:            strings.TrimSpace(strings.TrimSuffix(ch.cfg.Frequency, "MHz")),
		SigTime:                1,
		SRTP:                   vcsCore.SRTPEnabled,
	})
	if err != nil {
		ch.fsm.TransitionToFault(fmt.Errorf("failed to build SDP: %w", err))
		return err
	}

	s.LogEvent("SIP", "TX", "INFO", fmt.Sprintf("[%s] Sending ED-137C INVITE to %s (ptime: %dms, role: %s)", ch.cfg.Name, targetURI, ch.cfg.Ptime, ch.activeRole))
	call, sdpAnswerBytes, err := s.sipNode.Call(ctx, targetURI, sdpOffer)
	if err != nil {
		ch.fsm.TransitionToFault(fmt.Errorf("SIP INVITE failed: %w", err))
		s.LogEvent("SIP", "RX", "ERROR", fmt.Sprintf("[%s] SIP INVITE failed: %v", ch.cfg.Name, err))
		return fmt.Errorf("SIP call failed: %w", err)
	}

	answer, err := sip.ParseRadioSDP(sdpAnswerBytes)
	if err != nil {
		_ = call.Hangup(ctx)
		ch.fsm.TransitionToFault(fmt.Errorf("invalid SDP answer: %w", err))
		s.LogEvent("SIP", "RX", "ERROR", fmt.Sprintf("[%s] Invalid SDP answer: %v", ch.cfg.Name, err))
		return fmt.Errorf("failed to parse SDP answer: %w", err)
	}

	s.LogEvent("SIP", "RX", "INFO", fmt.Sprintf("[%s] Received 200 OK from %s (BSS:%s, R2S:%dms) -> Session Established", ch.cfg.Name, targetURI, answer.BSSMethod, answer.R2SKeepAlivePeriod))

	var onR2STimeout func()
	if vcsCore.R2SKeepAlivePeriodMs > 0 {
		chIDCopy := channelID
		onR2STimeout = func() {
			s.LogEvent("ED-137", "RX", "WARN", fmt.Sprintf("[%s] R2S Keepalive timeout detected", ch.cfg.Name))
			if ch.cfg.AutoFailover && ch.cfg.StandbyGRSSIPURI != "" {
				failCtx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
				defer cancel()
				_ = s.FailoverChannel(failCtx, chIDCopy)
			}
		}
	}

	rtpSess, err := media.NewRTPSession(media.RTPSessionConfig{
		LocalHost:              vcsCore.RTPHost,
		LocalPort:              localRTPPort,
		RemoteHost:             answer.IP,
		RemotePort:             answer.Port,
		PayloadType:            codec.PayloadTypePCMA,
		Ptime:                  ch.cfg.Ptime,
		JitterBufferMs:         ch.cfg.JitterBufferMs,
		ChannelName:            ch.cfg.Name,
		RawTap:                 s.liveCapture.RecordUDP,
		R2SKeepAlivePeriodMs:   vcsCore.R2SKeepAlivePeriodMs,
		R2SKeepAliveMultiplier: vcsCore.R2SKeepAliveMultiplier,
		OnR2STimeout:           onR2STimeout,
		Handler: func(ext *ed137.RadioHeaderExtension, pcmSamples []int16, seq uint16) {
			s.handleRadioRx(channelID, ext, pcmSamples)
		},
	})
	if err != nil {
		_ = call.Hangup(ctx)
		ch.fsm.TransitionToFault(fmt.Errorf("RTP session init failed: %w", err))
		s.LogEvent("ED-137", "INT", "ERROR", fmt.Sprintf("[%s] RTP session init failed: %v", ch.cfg.Name, err))
		return fmt.Errorf("failed to start RTP session: %w", err)
	}

	ch.activeCall = call
	ch.rtpSession = rtpSess
	ch.fsm.TransitionToConnected()

	s.LogEvent("ED-137", "INT", "INFO", fmt.Sprintf("[%s] RTP ready: local %s:%d <-> remote %s:%d", ch.cfg.Name, vcsCore.RTPHost, localRTPPort, answer.IP, answer.Port))
	slog.Info("Channel connected to GRS", "channel", channelID, "role", ch.activeRole, "remoteRTP", fmt.Sprintf("%s:%d", answer.IP, answer.Port))
	return nil
}

// FailoverChannel switches a channel between Main and Standby GRS URIs and reconnects.
func (s *VCSService) FailoverChannel(ctx context.Context, channelID string) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	if ch.cfg.StandbyGRSSIPURI == "" {
		ch.mu.Unlock()
		return fmt.Errorf("channel %s has no standby_grs_sip_uri configured", channelID)
	}
	wasMain := ch.activeURI == ch.cfg.GRSSIPURI || ch.activeURI == ""
	var nextURI, nextRole string
	if wasMain {
		nextURI = ch.cfg.StandbyGRSSIPURI
		nextRole = "Standby"
	} else {
		nextURI = ch.cfg.GRSSIPURI
		nextRole = ch.cfg.Role
		if nextRole == "" {
			nextRole = "Main"
		}
	}
	chName := ch.cfg.Name
	ch.mu.Unlock()

	_ = s.DisconnectChannel(ctx, channelID)

	ch.mu.Lock()
	ch.activeURI = nextURI
	ch.activeRole = nextRole
	ch.failoverCount++
	ch.mu.Unlock()

	s.LogEvent("SIP", "INT", "WARN", fmt.Sprintf("[%s] Failover triggered -> switching to %s (%s)", chName, nextRole, nextURI))
	return s.ConnectChannel(ctx, channelID)
}

// DisconnectChannel tears down the SIP call and RTP session.
func (s *VCSService) DisconnectChannel(ctx context.Context, channelID string) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	s.LogEvent("SIP", "TX", "INFO", fmt.Sprintf("[%s] Disconnecting: Sending BYE to %s", ch.cfg.Name, ch.activeURI))

	rtpSess := ch.rtpSession
	ch.rtpSession = nil

	activeCall := ch.activeCall
	ch.activeCall = nil

	txRecID := ch.txRecID
	ch.txRecID = ""

	rxRecID := ch.rxRecID
	ch.rxRecID = ""

	bssGrp := ch.cfg.BSSGroup
	ch.lastSQU = false
	ch.bssSelected = false
	ch.fsm.TransitionToDisconnected("User requested disconnect")
	ch.mu.Unlock()

	s.bssSelector.ClearChannel(bssGrp, channelID)

	if rtpSess != nil {
		rtpSess.StopTx()
		_ = rtpSess.Close()
	}

	if activeCall != nil {
		_ = activeCall.Hangup(ctx)
	}

	if txRecID != "" {
		_, _ = s.recorder.StopRecording(txRecID)
		_ = s.siprecClient.StopSession(ctx, txRecID)
	}
	if rxRecID != "" {
		_, _ = s.recorder.StopRecording(rxRecID)
		_ = s.siprecClient.StopSession(ctx, rxRecID)
	}

	s.LogEvent("ED-137", "INT", "INFO", fmt.Sprintf("[%s] Disconnected", ch.cfg.Name))
	return nil
}

// StartPTT initiates radio transmission on the channel (and coupled peer channels if configured).
func (s *VCSService) StartPTT(channelID string, pttType ed137.PTTType, pttID uint8) error {
	if err := s.startSinglePTT(channelID, pttType, pttID); err != nil {
		return err
	}
	// Key any connected peers in the same frequency coupling group
	if grp, peers := s.coupledPeers(channelID); grp != "" {
		for _, peerID := range peers {
			if err := s.startSinglePTT(peerID, pttType, pttID); err == nil {
				s.LogEvent("ED-137", "TX", "INFO", fmt.Sprintf("[Coupling:%s] Simultaneously keyed peer channel %s", grp, peerID))
			}
		}
	}
	return nil
}

func (s *VCSService) startSinglePTT(channelID string, pttType ed137.PTTType, pttID uint8) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	defer ch.mu.Unlock()

	if ch.rtpSession == nil {
		return fmt.Errorf("channel %s is not connected", channelID)
	}
	if strings.EqualFold(ch.cfg.TxRxMode, "Rx") {
		return fmt.Errorf("channel %s is configured as Rx-only", channelID)
	}

	if !ch.fsm.PTTDown() {
		return fmt.Errorf("cannot activate PTT from state %s", ch.fsm.State())
	}

	ch.pttStartTime = time.Now()
	ch.pttType = pttType

	// Start recording for this PTT transmission with ED-137 Vol.4 metadata
	ch.txRecID = fmt.Sprintf("tx-%s-%d", channelID, time.Now().UnixMilli())
	s.recorder.StartRecording(ch.txRecID, "Radio PTT (TX)", ch.cfg.Name)
	vcsCore := s.cfg.Core()
	localURI := fmt.Sprintf("sip:vcs@%s:%d", vcsCore.SIPHost, vcsCore.SIPPort)
	s.recorder.SetSessionMeta(ch.txRecID, ch.cfg.Frequency, localURI, ch.activeURI, pttType.String(), pttID)
	s.recorder.RecordEvent(ch.txRecID, "PTT_ON", fmt.Sprintf("Type=%s ID=%d", pttType.String(), pttID))

	if s.siprecClient != nil {
		recID := ch.txRecID
		chName := ch.cfg.Name
		freq := ch.cfg.Frequency
		peerURI := ch.activeURI
		go func() {
			if sdpOffer, err := sip.BuildRadioSDP(vcsCore.RTPHost, ch.rtpSession.LocalPort(), codec.PayloadTypePCMA, ch.cfg.Ptime); err == nil {
				recCtx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
				defer cancel()
				_ = s.siprecClient.StartSession(recCtx, siprec.SessionInfo{
					SessionID:   recID,
					ChannelName: chName,
					Frequency:   freq,
					LocalURI:    localURI,
					PeerURI:     peerURI,
				}, sdpOffer)
			}
		}()
	}

	toneGen := media.NewToneGenerator()
	ch.rtpSession.StartTx(pttType, pttID, false, func(nSamples int) []int16 {
		ch.mu.Lock()
		defer ch.mu.Unlock()

		var out []int16
		if len(ch.micBuffer) >= nSamples {
			out = ch.micBuffer[:nSamples]
			ch.micBuffer = ch.micBuffer[nSamples:]
		} else if ch.txSource == "tone" {
			out = toneGen.Generate1kHzTone(nSamples)
		} else if ch.voicePlayer != nil {
			out = ch.voicePlayer.NextFrame(nSamples)
		} else {
			out = toneGen.Generate1kHzTone(nSamples)
		}

		s.recorder.AppendSamples(ch.txRecID, out)
		return out
	})

	isSpeech := len(ch.micBuffer) == 0 && ch.txSource != "tone"
	s.LogEvent("ED-137", "TX", "INFO", fmt.Sprintf("[%s] PTT ON transmission started (Type: %s, ID: %d, Source: %s)",
		ch.cfg.Name, pttType.String(), pttID, map[bool]string{true: "ATC Voice (Human Speech)", false: "Microphone"}[isSpeech]))
	slog.Info("PTT Transmission started", "channel", channelID, "type", pttType)
	return nil
}

// SendVoiceTransmission transmits human ATC controller speech, then automatically releases PTT.
func (s *VCSService) SendVoiceTransmission(channelID string) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	if ch.voicePlayer != nil {
		ch.voicePlayer.Reset()
	}
	ch.txSource = "voice"
	ch.mu.Unlock()

	if err := s.StartPTT(channelID, ed137.PTTNormal, 1); err != nil {
		return err
	}

	s.LogEvent("ED-137", "TX", "INFO", fmt.Sprintf("[%s] 🗣️ ATC Controller Voice TX: \"Tokyo Tower, AeroVoice 123. Radio check, radio check. 1 2 3 4 5.\"", ch.cfg.Name))

	// Automatically release PTT after speech ends (~10.44s duration + 560ms buffer)
	go func() {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(11000 * time.Millisecond):
			_ = s.StopPTT(channelID)
			s.LogEvent("ED-137", "TX", "INFO", fmt.Sprintf("[%s] 🗣️ ATC Controller Voice TX completed (PTT released)", ch.cfg.Name))
		}
	}()

	return nil
}

// StopPTT ends radio transmission on the channel (and coupled peers if any).
func (s *VCSService) StopPTT(channelID string) error {
	if err := s.stopSinglePTT(channelID); err != nil {
		return err
	}
	if _, peers := s.coupledPeers(channelID); len(peers) > 0 {
		for _, peerID := range peers {
			_ = s.stopSinglePTT(peerID)
		}
	}
	return nil
}

func (s *VCSService) stopSinglePTT(channelID string) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	defer ch.mu.Unlock()

	if ch.rtpSession != nil {
		ch.rtpSession.StopTx()
	}

	if ch.txRecID != "" {
		s.recorder.RecordEvent(ch.txRecID, "PTT_OFF", "Transmission ended")
		_, _ = s.recorder.StopRecording(ch.txRecID)
		recID := ch.txRecID
		ch.txRecID = ""
		if s.siprecClient != nil {
			go func() {
				stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = s.siprecClient.StopSession(stopCtx, recID)
			}()
		}
	}

	ch.pttStartTime = time.Time{}
	ch.pttType = ed137.PTTOff
	ch.fsm.PTTUp()
	s.LogEvent("ED-137", "TX", "INFO", fmt.Sprintf("[%s] PTT OFF transmission stopped", ch.cfg.Name))
	slog.Info("PTT Transmission stopped", "channel", channelID)
	return nil
}

// FeedMicAudio provides live microphone PCM samples to transmitting channels or active phone call.
func (s *VCSService) FeedMicAudio(samples []int16) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Feed to transmitting radio channels
	for _, ch := range s.channels {
		ch.mu.Lock()
		if ch.fsm.State() == channel.StateTransmitting {
			ch.micBuffer = append(ch.micBuffer, samples...)
			if len(ch.micBuffer) > 8000 { // limit to 1s buffer
				ch.micBuffer = ch.micBuffer[len(ch.micBuffer)-8000:]
			}
		}
		ch.mu.Unlock()
	}

	// Feed to active telephony call
	s.phone.mu.Lock()
	if s.phone.active {
		s.phone.micBuffer = append(s.phone.micBuffer, samples...)
		if len(s.phone.micBuffer) > 8000 {
			s.phone.micBuffer = s.phone.micBuffer[len(s.phone.micBuffer)-8000:]
		}
	}
	s.phone.mu.Unlock()
}

func (s *VCSService) handleRadioRx(channelID string, ext *ed137.RadioHeaderExtension, samples []int16) {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	broadcaster := s.broadcaster
	s.mu.RUnlock()
	if !ok {
		return
	}

	ch.mu.Lock()
	ch.lastRxTime = time.Now()
	squ := false
	sqi := uint8(0)
	if ext != nil {
		squ = ext.Squelch
		sqi = ext.SQI
	}
	ch.lastSQU = squ
	ch.lastSQI = sqi

	// BSS (Best Signal Selection) arbitration when channel belongs to a BSS group
	bssWinner := true
	if ch.cfg.BSSGroup != "" {
		bssWinner = s.bssSelector.Update(ch.cfg.BSSGroup, channelID, squ, sqi)
	}
	ch.bssSelected = squ && bssWinner

	currState := ch.fsm.State()
	if squ && currState != channel.StateReceiving && currState != channel.StateTransmitting {
		ch.fsm.SquelchOn()
		ch.rxRecID = fmt.Sprintf("rx-%s-%d", channelID, time.Now().UnixMilli())
		s.recorder.StartRecording(ch.rxRecID, "Radio SQU (RX)", ch.cfg.Name)
		vcsCore := s.cfg.Core()
		localURI := fmt.Sprintf("sip:vcs@%s:%d", vcsCore.SIPHost, vcsCore.SIPPort)
		s.recorder.SetSessionMeta(ch.rxRecID, ch.cfg.Frequency, ch.activeURI, localURI, "SQU", 0)
		s.recorder.RecordEvent(ch.rxRecID, "SQU_ON", fmt.Sprintf("SQI=%d BSS=%v", sqi, bssWinner))
		s.LogEvent("ED-137", "RX", "INFO", fmt.Sprintf("[%s] Downlink SQUELCH ON (SQI: %d, BSS Selected: %v)", ch.cfg.Name, sqi, bssWinner))
	} else if !squ && currState == channel.StateReceiving {
		ch.fsm.SquelchOff()
		if ch.rxRecID != "" {
			s.recorder.RecordEvent(ch.rxRecID, "SQU_OFF", "Carrier lost")
			_, _ = s.recorder.StopRecording(ch.rxRecID)
			ch.rxRecID = ""
		}
		s.LogEvent("ED-137", "RX", "INFO", fmt.Sprintf("[%s] Downlink SQUELCH OFF", ch.cfg.Name))
	}

	if squ && ch.rxRecID != "" {
		if ch.rtpSession != nil {
			stat := ch.rtpSession.Stats()
			s.recorder.UpdateSessionQuality(ch.rxRecID, sqi, stat.LossRate)
		}
		s.recorder.AppendSamples(ch.rxRecID, samples)
	}
	ch.mu.Unlock()

	// Broadcast samples to UI for live playback & FFT spectrum display (only BSS winner if grouped)
	if broadcaster != nil && squ && bssWinner {
		broadcaster.BroadcastAudio(channelID, samples, true)
	}
}

// SetChannelJitterBuffer changes the jitter buffer target on the fly.
func (s *VCSService) SetChannelJitterBuffer(channelID string, bufferMs int) error {
	s.mu.RLock()
	ch, ok := s.channels[channelID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown channel: %s", channelID)
	}

	ch.mu.Lock()
	defer ch.mu.Unlock()
	ch.cfg.JitterBufferMs = bufferMs
	if ch.rtpSession != nil {
		ch.rtpSession.SetJitterBufferDepth(bufferMs)
	}
	s.LogEvent("RTP", "INT", "INFO", fmt.Sprintf("[%s] Jitter buffer size adjusted to %dms", ch.cfg.Name, bufferMs))
	return nil
}

// handleIncomingPhoneInvite processes incoming SIP INVITE calls (e.g. GRS -> VCS CallVCS).
func (s *VCSService) handleIncomingPhoneInvite(caller, recipient, callID string, sdpOffer []byte) ([]byte, error) {
	s.phone.mu.Lock()
	if s.phone.active || s.phone.incoming != nil {
		s.phone.mu.Unlock()
		s.LogEvent("SIP", "RX", "WARN", fmt.Sprintf("Rejected incoming call from %s (line busy)", caller))
		return nil, fmt.Errorf("telephony line busy")
	}

	telCfg := s.cfg.TelephonySettings()
	var pending *pendingIncomingCall
	if !telCfg.AutoAnswer {
		pending = &pendingIncomingCall{
			callID:     callID,
			caller:     caller,
			sdpOffer:   sdpOffer,
			decisionCh: make(chan bool, 1),
		}
		s.phone.incoming = pending
	}
	s.phone.mu.Unlock()

	s.LogEvent("SIP", "RX", "INFO", fmt.Sprintf("Incoming telephony call from %s (CallID: %s)", caller, callID))

	s.mu.RLock()
	broadcaster := s.broadcaster
	s.mu.RUnlock()
	if broadcaster != nil && pending != nil {
		broadcaster.BroadcastEvent("telephony_incoming", map[string]string{
			"caller":  caller,
			"call_id": callID,
		})
	}

	// Wait for operator Answer / Reject if manual answering is configured
	if pending != nil {
		timeoutSec := telCfg.RingTimeoutSeconds
		if timeoutSec <= 0 {
			timeoutSec = 15
		}
		timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
		defer timer.Stop()

		accepted := false
		select {
		case accepted = <-pending.decisionCh:
		case <-timer.C:
			s.LogEvent("SIP", "INT", "WARN", fmt.Sprintf("Incoming call from %s timed out (no answer)", caller))
		case <-s.ctx.Done():
		}

		s.phone.mu.Lock()
		if s.phone.incoming == pending {
			s.phone.incoming = nil
		}
		s.phone.mu.Unlock()

		if !accepted {
			return nil, fmt.Errorf("incoming call rejected or unanswered")
		}
	}

	offerInfo, err := sip.ParseRadioSDP(sdpOffer)
	if err != nil {
		return nil, fmt.Errorf("failed to parse incoming SDP offer: %w", err)
	}

	vcsCore := s.cfg.Core()
	localRTPPort := s.allocateRTPPort()
	ptime := offerInfo.Ptime
	if ptime != 10 && ptime != 20 {
		ptime = 20
	}

	sdpAnswer, err := sip.BuildED137SDP(vcsCore.RTPHost, localRTPPort, codec.PayloadTypePCMA, ptime, sip.RadioSDPOptions{
		SessionType: "Phone",
		TxRxMode:    "TxRx",
		SRTP:        vcsCore.SRTPEnabled,
	})
	if err != nil {
		return nil, err
	}

	recID := fmt.Sprintf("phone-in-%d", time.Now().UnixMilli())
	s.recorder.StartRecording(recID, "Phone Call (Incoming)", caller)
	s.recorder.SetSessionMeta(recID, "Telephony", caller, recipient, "DA-IN", 0)

	rtpSess, err := media.NewRTPSession(media.RTPSessionConfig{
		LocalHost:      vcsCore.RTPHost,
		LocalPort:      localRTPPort,
		RemoteHost:     offerInfo.IP,
		RemotePort:     offerInfo.Port,
		PayloadType:    codec.PayloadTypePCMA,
		Ptime:          ptime,
		JitterBufferMs: 40,
		ChannelName:    "Telephony-Incoming",
		RawTap:         s.liveCapture.RecordUDP,
		Handler: func(ext *ed137.RadioHeaderExtension, pcmSamples []int16, seq uint16) {
			s.recorder.AppendSamples(recID, pcmSamples)
			s.mu.RLock()
			b := s.broadcaster
			s.mu.RUnlock()
			if b != nil {
				b.BroadcastAudio("telephony", pcmSamples, true)
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize incoming phone RTP: %w", err)
	}

	s.phone.mu.Lock()
	s.phone.active = true
	s.phone.callID = callID
	s.phone.targetURI = caller
	s.phone.mode = "incoming"
	s.phone.startTime = time.Now()
	s.phone.activeCall = nil
	s.phone.rtpSession = rtpSess
	s.phone.recID = recID
	s.phone.mu.Unlock()

	rtpSess.StartTx(ed137.PTTNormal, 0, false, func(nSamples int) []int16 {
		s.phone.mu.Lock()
		defer s.phone.mu.Unlock()
		out := make([]int16, nSamples)
		if len(s.phone.micBuffer) >= nSamples {
			out = s.phone.micBuffer[:nSamples]
			s.phone.micBuffer = s.phone.micBuffer[nSamples:]
		}
		s.recorder.AppendSamples(recID, out)
		return out
	})

	s.LogEvent("SIP", "TX", "INFO", fmt.Sprintf("Answered incoming call from %s (200 OK)", caller))
	return sdpAnswer, nil
}

func (s *VCSService) handleIncomingPhoneBye(callID string) {
	s.phone.mu.Lock()
	if !s.phone.active || (s.phone.callID != "" && s.phone.callID != callID) {
		s.phone.mu.Unlock()
		return
	}
	rtpSess := s.phone.rtpSession
	s.phone.rtpSession = nil
	s.phone.activeCall = nil
	recID := s.phone.recID
	s.phone.recID = ""
	target := s.phone.targetURI
	s.phone.active = false
	s.phone.callID = ""
	s.phone.mu.Unlock()

	if rtpSess != nil {
		rtpSess.StopTx()
		_ = rtpSess.Close()
	}
	if recID != "" {
		_, _ = s.recorder.StopRecording(recID)
	}
	s.LogEvent("SIP", "RX", "INFO", fmt.Sprintf("Remote party ended phone call via BYE (%s)", target))
}

// AnswerIncomingCall accepts a currently ringing incoming telephony call.
func (s *VCSService) AnswerIncomingCall() error {
	s.phone.mu.Lock()
	pending := s.phone.incoming
	s.phone.mu.Unlock()

	if pending == nil {
		return fmt.Errorf("no incoming call ringing")
	}
	select {
	case pending.decisionCh <- true:
		return nil
	default:
		return fmt.Errorf("incoming call already decided")
	}
}

// RejectIncomingCall declines a currently ringing incoming telephony call.
func (s *VCSService) RejectIncomingCall() error {
	s.phone.mu.Lock()
	pending := s.phone.incoming
	s.phone.mu.Unlock()

	if pending == nil {
		return fmt.Errorf("no incoming call ringing")
	}
	select {
	case pending.decisionCh <- false:
		return nil
	default:
		return fmt.Errorf("incoming call already decided")
	}
}

// DialDA initiates a Direct Access phone call.
func (s *VCSService) DialDA(ctx context.Context, daID string, mode string) error {
	s.mu.RLock()
	var targetURI string
	for _, da := range s.cfg.TelephonySettings().DirectAccess {
		if da.ID == daID {
			targetURI = da.TargetSIPURI
			break
		}
	}
	s.mu.RUnlock()

	if targetURI == "" {
		return fmt.Errorf("unknown DA id: %s", daID)
	}

	return s.DialURI(ctx, targetURI, mode)
}

// DialURI initiates a telephony call to target SIP URI.
func (s *VCSService) DialURI(ctx context.Context, targetURI string, mode string) error {
	s.phone.mu.Lock()
	defer s.phone.mu.Unlock()

	if s.phone.active {
		return fmt.Errorf("a phone call is already active")
	}

	if mode == "" {
		mode = "normal"
	}

	vcsCore := s.cfg.Core()
	localRTPPort := s.allocateRTPPort()

	sdpOffer, err := sip.BuildED137SDP(vcsCore.RTPHost, localRTPPort, codec.PayloadTypePCMA, 20, sip.RadioSDPOptions{
		SessionType: "Phone",
		TxRxMode:    "TxRx",
		SRTP:        vcsCore.SRTPEnabled,
	})
	if err != nil {
		return fmt.Errorf("failed to build phone SDP offer: %w", err)
	}

	s.LogEvent("SIP", "TX", "INFO", fmt.Sprintf("Dialing phone call to %s (mode: %s)", targetURI, mode))
	call, sdpAnswerBytes, err := s.sipNode.Call(ctx, targetURI, sdpOffer)
	if err != nil {
		s.LogEvent("SIP", "RX", "ERROR", fmt.Sprintf("Phone call to %s failed: %v", targetURI, err))
		return fmt.Errorf("SIP call to %s failed: %w", targetURI, err)
	}

	answer, err := sip.ParseRadioSDP(sdpAnswerBytes)
	if err != nil {
		_ = call.Hangup(ctx)
		s.LogEvent("SIP", "RX", "ERROR", fmt.Sprintf("Phone SDP parse error: %v", err))
		return fmt.Errorf("failed to parse SDP answer: %w", err)
	}

	recID := fmt.Sprintf("phone-%d", time.Now().UnixMilli())
	s.recorder.StartRecording(recID, "Phone Call", targetURI)
	localURI := fmt.Sprintf("sip:vcs@%s:%d", vcsCore.SIPHost, vcsCore.SIPPort)
	s.recorder.SetSessionMeta(recID, "Telephony", localURI, targetURI, mode, 0)

	toneGen := media.NewToneGenerator()

	rtpSess, err := media.NewRTPSession(media.RTPSessionConfig{
		LocalHost:      vcsCore.RTPHost,
		LocalPort:      localRTPPort,
		RemoteHost:     answer.IP,
		RemotePort:     answer.Port,
		PayloadType:    codec.PayloadTypePCMA,
		Ptime:          20,
		JitterBufferMs: 40,
		ChannelName:    "Telephony",
		RawTap:         s.liveCapture.RecordUDP,
		Handler: func(ext *ed137.RadioHeaderExtension, pcmSamples []int16, seq uint16) {
			s.phone.mu.Lock()
			if s.phone.mode == "echo" {
				s.phone.echoBuffer = append(s.phone.echoBuffer, pcmSamples)
			}
			s.recorder.AppendSamples(recID, pcmSamples)
			s.phone.mu.Unlock()

			s.mu.RLock()
			broadcaster := s.broadcaster
			s.mu.RUnlock()
			if broadcaster != nil {
				broadcaster.BroadcastAudio("telephony", pcmSamples, true)
			}
		},
	})
	if err != nil {
		_ = call.Hangup(ctx)
		s.LogEvent("RTP", "INT", "ERROR", fmt.Sprintf("Phone RTP init failed: %v", err))
		return fmt.Errorf("failed to initialize phone RTP: %w", err)
	}

	s.phone.active = true
	s.phone.callID = call.CallID
	s.phone.targetURI = targetURI
	s.phone.mode = mode
	s.phone.startTime = time.Now()
	s.phone.activeCall = call
	s.phone.rtpSession = rtpSess
	s.phone.recID = recID
	s.phone.echoBuffer = make([][]int16, 0)

	// Audio source generator function
	audioSrc := func(nSamples int) []int16 {
		s.phone.mu.Lock()
		defer s.phone.mu.Unlock()

		out := make([]int16, nSamples)
		switch s.phone.mode {
		case "speech":
			if s.phone.voicePlayer != nil {
				out = s.phone.voicePlayer.NextFrame(nSamples)
			}
		case "tone":
			out = toneGen.Generate1kHzTone(nSamples)
		case "echo":
			// Loopback mode: wait 300ms (15 frames @ 20ms) then send received audio back
			if len(s.phone.echoBuffer) > 15 {
				out = s.phone.echoBuffer[0]
				s.phone.echoBuffer = s.phone.echoBuffer[1:]
			}
		default:
			if len(s.phone.micBuffer) >= nSamples {
				out = s.phone.micBuffer[:nSamples]
				s.phone.micBuffer = s.phone.micBuffer[nSamples:]
			}
		}

		s.recorder.AppendSamples(recID, out)
		return out
	}

	rtpSess.StartTx(ed137.PTTNormal, 0, false, audioSrc)
	s.LogEvent("SIP", "RX", "INFO", fmt.Sprintf("Phone call connected with %s (mode: %s)", targetURI, mode))
	slog.Info("Phone call established", "target", targetURI, "mode", mode)
	return nil
}

// HangupPhone terminates the active telephone call.
func (s *VCSService) HangupPhone(ctx context.Context) error {
	s.phone.mu.Lock()
	if !s.phone.active {
		s.phone.mu.Unlock()
		return nil
	}

	targetURI := s.phone.targetURI
	s.LogEvent("SIP", "TX", "INFO", fmt.Sprintf("Terminating phone call with %s", targetURI))

	rtpSess := s.phone.rtpSession
	s.phone.rtpSession = nil

	call := s.phone.activeCall
	s.phone.activeCall = nil

	recID := s.phone.recID
	s.phone.recID = ""

	s.phone.active = false
	s.phone.callID = ""
	s.phone.mu.Unlock()

	if rtpSess != nil {
		rtpSess.StopTx()
		_ = rtpSess.Close()
	}

	if call != nil {
		_ = call.Hangup(ctx)
	}

	if recID != "" {
		_, _ = s.recorder.StopRecording(recID)
	}

	s.LogEvent("SIP", "INT", "INFO", fmt.Sprintf("Phone call ended (target: %s)", targetURI))
	slog.Info("Phone call terminated", "target", targetURI)
	return nil
}

// ChannelSnapshots returns real-time state snapshots for all configured radio channels.
func (s *VCSService) ChannelSnapshots() []ChannelStateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snapshots := make([]ChannelStateSnapshot, 0, len(s.channels))
	for _, chCfg := range s.cfg.ChannelList() {
		ch, ok := s.channels[chCfg.ID]
		if !ok {
			continue
		}

		coupledGrp := ""
		for g, ids := range s.coupledGroups {
			for _, id := range ids {
				if id == chCfg.ID {
					coupledGrp = g
					break
				}
			}
		}

		ch.mu.Lock()
		if ch.lastSQU && time.Since(ch.lastRxTime) > 80*time.Millisecond {
			ch.lastSQU = false
			ch.bssSelected = false
			ch.fsm.SquelchOff()
			s.bssSelector.ClearChannel(ch.cfg.BSSGroup, ch.cfg.ID)
			if ch.rxRecID != "" {
				_, _ = s.recorder.StopRecording(ch.rxRecID)
				ch.rxRecID = ""
			}
		}

		st := ch.fsm.State()
		snap := ChannelStateSnapshot{
			ID:               ch.cfg.ID,
			Name:             ch.cfg.Name,
			Frequency:        ch.cfg.Frequency,
			GRSSIPURI:        ch.cfg.GRSSIPURI,
			StandbyGRSSIPURI: ch.cfg.StandbyGRSSIPURI,
			ActiveURI:        ch.activeURI,
			Role:             ch.cfg.Role,
			ActiveRole:       ch.activeRole,
			BSSGroup:         ch.cfg.BSSGroup,
			BSSSelected:      ch.bssSelected,
			CoupledGroup:     coupledGrp,
			Ptime:            ch.cfg.Ptime,
			JitterBufferMs:   ch.cfg.JitterBufferMs,
			State:            string(st),
			PTTActive:        st == channel.StateTransmitting,
			PTTType:          ch.pttType.String(),
			SQUActive:        ch.lastSQU,
			SQI:              ch.lastSQI,
			FailoverCount:    ch.failoverCount,
			Volume:           ch.volume,
		}

		if ch.rtpSession != nil {
			stat := ch.rtpSession.Stats()
			snap.RxJitterMs = stat.RxJitterMs
			snap.TxJitterMs = stat.TxVarianceMs
			snap.RxPackets = stat.PacketsReceived
			snap.TxPackets = stat.PacketsSent
			snap.LostPackets = stat.PacketsLost
			snap.LossRatePct = stat.LossRate
			snap.JitterDroppedLate = stat.JitterDroppedLate
			snap.R2SKeepalivesRx = stat.R2SKeepalivesRx
			snap.R2SKeepalivesTx = stat.R2SKeepalivesTx
		}
		ch.mu.Unlock()

		snapshots = append(snapshots, snap)
	}

	return snapshots
}

// TelephonySnapshot returns current telephony status.
func (s *VCSService) TelephonySnapshot() TelephonyStateSnapshot {
	s.phone.mu.RLock()
	defer s.phone.mu.RUnlock()

	snap := TelephonyStateSnapshot{
		Active: s.phone.active,
		Target: s.phone.targetURI,
		Mode:   s.phone.mode,
		State:  "idle",
	}

	if s.phone.incoming != nil {
		snap.Ringing = true
		snap.State = "ringing"
		snap.IncomingCaller = s.phone.incoming.caller
		snap.IncomingCallID = s.phone.incoming.callID
	}

	if s.phone.active {
		snap.State = "connected"
		snap.DurationS = time.Since(s.phone.startTime).Seconds()
		if s.phone.rtpSession != nil {
			stat := s.phone.rtpSession.Stats()
			snap.RxJitterMs = stat.RxJitterMs
			snap.TxJitterMs = stat.TxVarianceMs
		}
	}

	return snap
}

// SupervisionStatuses returns latest health check results for all GRS nodes.
func (s *VCSService) SupervisionStatuses() []SupervisionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()

	res := make([]SupervisionStatus, 0, len(s.supervision))
	for _, stat := range s.supervision {
		res = append(res, *stat)
	}
	return res
}

// MetricsSnapshot collects current VCS telemetry for Prometheus exposition.
func (s *VCSService) MetricsSnapshot() metrics.VCSSnapshot {
	chSnaps := s.ChannelSnapshots()
	chMetrics := make([]metrics.VCSChannelMetric, 0, len(chSnaps))
	for _, c := range chSnaps {
		chMetrics = append(chMetrics, metrics.VCSChannelMetric{
			ID:                c.ID,
			Name:              c.Name,
			Frequency:         c.Frequency,
			ActiveRole:        c.ActiveRole,
			Connected:         c.State == string(channel.StateConnected) || c.State == string(channel.StateTransmitting) || c.State == string(channel.StateReceiving),
			PTTActive:         c.PTTActive,
			SQUActive:         c.SQUActive,
			BSSSelected:       c.BSSSelected,
			SQI:               c.SQI,
			RxJitterMs:        c.RxJitterMs,
			LossRatePct:       c.LossRatePct,
			RxPackets:         c.RxPackets,
			TxPackets:         c.TxPackets,
			JitterDroppedLate: c.JitterDroppedLate,
			FailoverCount:     c.FailoverCount,
		})
	}

	supSnaps := s.SupervisionStatuses()
	supMetrics := make([]metrics.SupervisionMetric, 0, len(supSnaps))
	for _, st := range supSnaps {
		supMetrics = append(supMetrics, metrics.SupervisionMetric{
			TargetURI:  st.TargetURI,
			Online:     st.Status == "online",
			RTTMs:      st.RTTMs,
			CheckCount: st.CheckCount,
			FailCount:  st.FailCount,
		})
	}

	return metrics.VCSSnapshot{
		Channels:        chMetrics,
		Supervision:     supMetrics,
		TelephonyActive: s.TelephonySnapshot().Active,
		RecordingsCount: len(s.recorder.Recordings()),
		LiveCapturePkts: s.liveCapture.Status().PacketCount,
	}
}

func (s *VCSService) supervisionLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.runSupervisionChecks()
		}
	}
}

func (s *VCSService) squelchWatchdogLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.checkSquelchTimeouts()
			s.checkStuckMicTimeouts()
		}
	}
}

func (s *VCSService) checkSquelchTimeouts() {
	s.mu.RLock()
	channels := make([]*RadioChannel, 0, len(s.channels))
	for _, ch := range s.channels {
		channels = append(channels, ch)
	}
	s.mu.RUnlock()

	for _, ch := range channels {
		ch.mu.Lock()
		if ch.lastSQU && time.Since(ch.lastRxTime) > 80*time.Millisecond {
			ch.lastSQU = false
			ch.bssSelected = false
			ch.fsm.SquelchOff()
			s.bssSelector.ClearChannel(ch.cfg.BSSGroup, ch.cfg.ID)
			if ch.rxRecID != "" {
				s.recorder.RecordEvent(ch.rxRecID, "SQU_OFF", "Squelch timeout")
				_, _ = s.recorder.StopRecording(ch.rxRecID)
				ch.rxRecID = ""
				s.LogEvent("ED-137", "RX", "INFO", fmt.Sprintf("[%s] Downlink SQUELCH OFF (Audio log recorded)", ch.cfg.Name))
			}
		}
		ch.mu.Unlock()
	}
}

func (s *VCSService) checkStuckMicTimeouts() {
	globalTimeout := s.cfg.Core().TxTimeoutSeconds

	s.mu.RLock()
	channels := make([]*RadioChannel, 0, len(s.channels))
	for _, ch := range s.channels {
		channels = append(channels, ch)
	}
	s.mu.RUnlock()

	for _, ch := range channels {
		ch.mu.Lock()
		timeoutSec := ch.cfg.TxTimeoutSeconds
		if timeoutSec <= 0 {
			timeoutSec = globalTimeout
		}
		stuck := timeoutSec > 0 && ch.fsm.State() == channel.StateTransmitting &&
			!ch.pttStartTime.IsZero() && time.Since(ch.pttStartTime) > time.Duration(timeoutSec)*time.Second
		chID := ch.cfg.ID
		chName := ch.cfg.Name
		ch.mu.Unlock()

		if stuck {
			s.LogEvent("ED-137", "TX", "WARN", fmt.Sprintf("[%s] Stuck-Mic protection triggered after %ds -> Auto-releasing PTT", chName, timeoutSec))
			_ = s.stopSinglePTT(chID)
		}
	}
}

func (s *VCSService) runSupervisionChecks() {
	s.mu.RLock()
	targets := make([]string, 0, len(s.supervision))
	for t := range s.supervision {
		targets = append(targets, t)
	}
	s.mu.RUnlock()

	for _, target := range targets {
		func(tgt string) {
			defer func() {
				if r := recover(); r != nil {
					slog.Debug("Supervision ping panic recovered", "target", tgt, "error", r)
				}
			}()

			ctx, cancel := context.WithTimeout(s.ctx, 800*time.Millisecond)
			defer cancel()
			rtt, err := s.sipNode.Ping(ctx, tgt)

			wentOffline := false
			s.mu.Lock()
			stat, ok := s.supervision[tgt]
			if ok {
				stat.CheckCount++
				stat.LastCheck = time.Now()
				oldStatus := stat.Status
				if err != nil {
					stat.FailCount++
					stat.Status = "offline"
					stat.RTTMs = 0
					if oldStatus != "offline" {
						wentOffline = true
						s.LogEvent("SIP", "RX", "WARN", fmt.Sprintf("Supervision: Node %s went OFFLINE (Ping failed)", tgt))
					}
				} else {
					stat.Status = "online"
					stat.RTT = rtt
					stat.RTTMs = float64(rtt.Microseconds()) / 1000.0
					if oldStatus != "online" {
						s.LogEvent("SIP", "RX", "INFO", fmt.Sprintf("Supervision: Node %s is ONLINE (RTT: %.2fms)", tgt, stat.RTTMs))
					}
				}
			}
			s.mu.Unlock()

			if wentOffline {
				s.checkAutoFailover(tgt)
			}
		}(target)
	}
}

func (s *VCSService) checkAutoFailover(offlineURI string) {
	s.mu.RLock()
	var toFailover []string
	for id, ch := range s.channels {
		ch.mu.RLock()
		st := ch.fsm.State()
		isConnected := st == channel.StateConnected || st == channel.StateTransmitting || st == channel.StateReceiving
		if isConnected && ch.cfg.AutoFailover && ch.activeURI == offlineURI && ch.cfg.StandbyGRSSIPURI != "" {
			toFailover = append(toFailover, id)
		}
		ch.mu.RUnlock()
	}
	s.mu.RUnlock()

	for _, chID := range toFailover {
		failCtx, cancel := context.WithTimeout(s.ctx, 4*time.Second)
		_ = s.FailoverChannel(failCtx, chID)
		cancel()
	}
}

// Close gracefully terminates all channel sessions, phone calls, and background workers.
func (s *VCSService) Close() error {
	s.cancel()
	s.wg.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_ = s.HangupPhone(ctx)

	s.mu.RLock()
	chIDs := make([]string, 0, len(s.channels))
	for id := range s.channels {
		chIDs = append(chIDs, id)
	}
	s.mu.RUnlock()

	for _, id := range chIDs {
		_ = s.DisconnectChannel(ctx, id)
	}

	_ = s.sipNode.Close()
	return nil
}
