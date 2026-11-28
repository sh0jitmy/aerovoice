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

package media

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"sync"
	"time"

	"github.com/pion/rtp/v2"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
)

// PacketHandler is called when a valid RTP packet is ready for playout.
type PacketHandler func(ext *ed137.RadioHeaderExtension, pcmSamples []int16, seq uint16)

// RawPacketTap is an optional callback invoked for every sent/received raw RTP UDP packet (e.g., for Live PCAP capture).
type RawPacketTap func(srcIP string, srcPort uint16, dstIP string, dstPort uint16, payload []byte)

// RTPSession manages an active bidirectional RTP stream over UDP.
type RTPSession struct {
	mu           sync.RWMutex
	conn         *net.UDPConn
	localAddr    *net.UDPAddr
	remoteAddr   *net.UDPAddr
	stats        *StreamStats
	jitterBuffer *JitterBuffer
	handler      PacketHandler
	rawTap       RawPacketTap

	// Stream settings
	payloadType uint8 // 8 (PCMA) or 0 (PCMU)
	ptime       int   // 10 or 20 ms
	ssrc        uint32
	seq         uint16
	timestamp   uint32

	// Tx State
	isTransmitting bool
	currentPTTType ed137.PTTType
	currentPTTID   uint8
	currentSQU     bool
	currentSQI     uint8
	audioSource    func(nSamples int) []int16

	// R2S Keepalive (ED-137C Vol 1)
	r2sEnabled    bool
	r2sPeriodMs   int
	r2sMultiplier int
	lastRxAnyTime time.Time
	r2sOnTimeout  func()
	r2sTimedOut   bool
	r2sCancel     context.CancelFunc

	// Impairment injection (for GRS testing)
	injJitterMs int
	injLossPct  int

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// RTPSessionConfig holds parameters to initialize an RTPSession.
type RTPSessionConfig struct {
	LocalHost              string
	LocalPort              int
	RemoteHost             string
	RemotePort             int
	PayloadType            uint8 // 8 (PCMA) or 0 (PCMU)
	Ptime                  int   // 10 or 20
	JitterBufferMs         int   // e.g. 40
	ChannelName            string
	Handler                PacketHandler
	RawTap                 RawPacketTap
	R2SKeepAlivePeriodMs   int // > 0 enables ED-137C R2S keepalive
	R2SKeepAliveMultiplier int
	OnR2STimeout           func()
}

// NewRTPSession creates and binds an RTP UDP session.
func NewRTPSession(cfg RTPSessionConfig) (*RTPSession, error) {
	bindHost := cfg.LocalHost
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	localAddr, err := net.ResolveUDPAddr("udp", fmt.Sprintf("%s:%d", bindHost, cfg.LocalPort))
	if err != nil {
		return nil, fmt.Errorf("invalid local address: %w", err)
	}

	conn, err := net.ListenUDP("udp", localAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to bind UDP port %s:%d: %w", bindHost, cfg.LocalPort, err)
	}

	var remoteAddr *net.UDPAddr
	if cfg.RemoteHost != "" && cfg.RemotePort > 0 {
		remoteAddr, err = net.ResolveUDPAddr("udp", fmt.Sprintf("%s:%d", cfg.RemoteHost, cfg.RemotePort))
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("invalid remote address: %w", err)
		}
	}

	if cfg.Ptime != 10 && cfg.Ptime != 20 {
		cfg.Ptime = 10
	}
	if cfg.PayloadType != codec.PayloadTypePCMA && cfg.PayloadType != codec.PayloadTypePCMU {
		cfg.PayloadType = codec.PayloadTypePCMA
	}
	if cfg.JitterBufferMs == 0 {
		cfg.JitterBufferMs = 40
	}

	ctx, cancel := context.WithCancel(context.Background())

	session := &RTPSession{
		conn:          conn,
		localAddr:     conn.LocalAddr().(*net.UDPAddr),
		remoteAddr:    remoteAddr,
		stats:         NewStreamStats(cfg.ChannelName),
		jitterBuffer:  NewJitterBuffer(cfg.JitterBufferMs, true),
		handler:       cfg.Handler,
		rawTap:        cfg.RawTap,
		payloadType:   cfg.PayloadType,
		ptime:         cfg.Ptime,
		ssrc:          GenerateRandomSSRC(),
		currentSQI:    100,
		lastRxAnyTime: time.Now(),
		ctx:           ctx,
		cancel:        cancel,
	}

	// Start Rx and Jitter Buffer Playout loops
	session.wg.Add(2)
	go session.rxLoop()
	go session.playoutLoop()

	if cfg.R2SKeepAlivePeriodMs > 0 {
		mult := cfg.R2SKeepAliveMultiplier
		if mult <= 0 {
			mult = 10
		}
		session.EnableR2SKeepalive(cfg.R2SKeepAlivePeriodMs, mult, cfg.OnR2STimeout)
	}

	return session, nil
}

// SetRawTap sets or clears the raw UDP packet tap for live PCAP capture.
func (s *RTPSession) SetRawTap(tap RawPacketTap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rawTap = tap
}

// EnableR2SKeepalive starts periodic ED-137C R2S keepalive packets when idle and monitors peer keepalives.
func (s *RTPSession) EnableR2SKeepalive(periodMs, multiplier int, onTimeout func()) {
	s.mu.Lock()
	if s.r2sCancel != nil {
		s.r2sCancel()
	}
	if periodMs < 20 {
		periodMs = 200
	}
	if multiplier < 2 {
		multiplier = 10
	}
	r2sCtx, r2sCancel := context.WithCancel(s.ctx)
	s.r2sEnabled = true
	s.r2sPeriodMs = periodMs
	s.r2sMultiplier = multiplier
	s.r2sOnTimeout = onTimeout
	s.r2sTimedOut = false
	s.lastRxAnyTime = time.Now()
	s.r2sCancel = r2sCancel
	s.wg.Add(1)
	s.mu.Unlock()

	go s.r2sLoop(r2sCtx, time.Duration(periodMs)*time.Millisecond, time.Duration(periodMs*multiplier)*time.Millisecond)
}

func (s *RTPSession) r2sLoop(ctx context.Context, period, timeout time.Duration) {
	defer s.wg.Done()
	ticker := time.NewTicker(period)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.RLock()
			transmitting := s.isTransmitting
			remote := s.remoteAddr
			pt := s.payloadType
			sqi := s.currentSQI
			lastRx := s.lastRxAnyTime
			timedOut := s.r2sTimedOut
			onTimeout := s.r2sOnTimeout
			s.mu.RUnlock()

			// Send empty-payload R2S keepalive packet when idle and peer is configured
			if !transmitting && remote != nil {
				s.sendR2SKeepalive(remote, pt, sqi)
			}

			// Detect peer R2S timeout
			if remote != nil && !timedOut && time.Since(lastRx) > timeout {
				s.mu.Lock()
				s.r2sTimedOut = true
				s.mu.Unlock()
				if onTimeout != nil {
					go onTimeout()
				}
			}
		}
	}
}

func (s *RTPSession) sendR2SKeepalive(remote *net.UDPAddr, pt, sqi uint8) {
	ext := &ed137.RadioHeaderExtension{
		PTTType: ed137.PTTOff,
		Squelch: false,
		PTTID:   0,
		SQI:     sqi,
	}
	extPayload := ext.EncodePayload()

	s.mu.Lock()
	s.seq++
	seq := s.seq
	ts := s.timestamp
	tap := s.rawTap
	local := s.localAddr
	s.mu.Unlock()

	packet := &rtp.Packet{
		Header: rtp.Header{
			Version:          2,
			PayloadType:      pt,
			SequenceNumber:   seq,
			Timestamp:        ts,
			SSRC:             s.ssrc,
			Extension:        true,
			ExtensionProfile: ed137.ProfileED137Radio,
		},
		Payload: nil, // Empty payload designates ED-137C R2S Keepalive
	}
	_ = packet.SetExtension(0, extPayload)

	data, err := packet.Marshal()
	if err != nil {
		return
	}
	if _, err := s.conn.WriteToUDP(data, remote); err == nil {
		s.stats.IncR2SKeepaliveTx()
		if tap != nil && local != nil {
			//nolint:gosec // G115: UDP port fits uint16
			tap(local.IP.String(), uint16(local.Port), remote.IP.String(), uint16(remote.Port), data)
		}
	}
}

// SetRemoteAddr dynamically sets or updates the destination RTP address.
func (s *RTPSession) SetRemoteAddr(host string, port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	addr, err := net.ResolveUDPAddr("udp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return fmt.Errorf("failed to resolve remote address: %w", err)
	}
	s.remoteAddr = addr
	return nil
}

// LocalPort returns the bound UDP port.
func (s *RTPSession) LocalPort() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conn.LocalAddr().(*net.UDPAddr).Port
}

// SetPtime updates packetization time (10ms or 20ms).
func (s *RTPSession) SetPtime(ptime int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ptime == 10 || ptime == 20 {
		s.ptime = ptime
	}
}

// SetImpairment configures artificial jitter and loss injection for testing.
func (s *RTPSession) SetImpairment(jitterMs, lossPercent int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.injJitterMs = jitterMs
	s.injLossPct = lossPercent
}

// SetJitterBufferDepth updates the receiver jitter buffer depth.
func (s *RTPSession) SetJitterBufferDepth(depthMs int) {
	s.jitterBuffer.SetTargetDelay(depthMs)
}

// JitterBufferDepth returns current depth in ms.
func (s *RTPSession) JitterBufferDepth() int {
	return s.jitterBuffer.TargetDelayMs()
}

// StartTx starts sending RTP packets using the given audio generator.
func (s *RTPSession) StartTx(pttType ed137.PTTType, pttID uint8, squelch bool, source func(nSamples int) []int16) {
	s.mu.Lock()
	defer s.mu.Unlock()

	alreadyRunning := s.isTransmitting
	s.isTransmitting = true
	s.currentPTTType = pttType
	s.currentPTTID = pttID
	s.currentSQU = squelch
	s.audioSource = source

	if !alreadyRunning {
		s.wg.Add(1)
		go s.txLoop()
	}
}

// StopTx ceases transmitting RTP packets and sends a trailing ED-137C PTT=OFF/SQU=OFF signaling packet.
func (s *RTPSession) StopTx() {
	s.mu.Lock()
	wasTx := s.isTransmitting
	remote := s.remoteAddr
	pt := s.payloadType
	sqi := s.currentSQI
	s.isTransmitting = false
	s.mu.Unlock()

	if wasTx && remote != nil {
		// Send one final trailing silence frame with PTT=OFF and SQU=OFF for immediate squelch release
		s.sendTrailingRelease(remote, pt, sqi)
	}
}

func (s *RTPSession) sendTrailingRelease(remote *net.UDPAddr, pt, sqi uint8) {
	ext := &ed137.RadioHeaderExtension{
		PTTType: ed137.PTTOff,
		Squelch: false,
		PTTID:   0,
		SQI:     sqi,
	}
	extPayload := ext.EncodePayload()
	silence := make([]int16, 80)
	var payload []byte
	if pt == codec.PayloadTypePCMA {
		payload = codec.EncodeALaw(silence)
	} else {
		payload = codec.EncodeULaw(silence)
	}

	s.mu.Lock()
	s.seq++
	s.timestamp += 80
	seq := s.seq
	ts := s.timestamp
	s.mu.Unlock()

	packet := &rtp.Packet{
		Header: rtp.Header{
			Version:          2,
			PayloadType:      pt,
			SequenceNumber:   seq,
			Timestamp:        ts,
			SSRC:             s.ssrc,
			Extension:        true,
			ExtensionProfile: ed137.ProfileED137Radio,
		},
		Payload: payload,
	}
	_ = packet.SetExtension(0, extPayload)
	if data, err := packet.Marshal(); err == nil {
		_, _ = s.conn.WriteToUDP(data, remote)
	}
}

// UpdateTxSignaling updates PTT/Squelch on an active stream without stopping the loop.
func (s *RTPSession) UpdateTxSignaling(pttType ed137.PTTType, pttID uint8, squelch bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currentPTTType = pttType
	s.currentPTTID = pttID
	s.currentSQU = squelch
}

// SetSQI sets the Signal Quality Index included in outgoing ED-137 header extensions.
func (s *RTPSession) SetSQI(sqi uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sqi > 100 {
		sqi = 100
	}
	s.currentSQI = sqi
}

// Stats returns a snapshot of stream metrics.
func (s *RTPSession) Stats() StreamStatsSnapshot {
	s.stats.SetJitterDroppedLate(s.jitterBuffer.DroppedLateCount())
	return s.stats.Snapshot()
}

// Close terminates the RTP session and releases the UDP port.
func (s *RTPSession) Close() error {
	s.cancel()
	s.mu.Lock()
	s.isTransmitting = false
	if s.r2sCancel != nil {
		s.r2sCancel()
	}
	s.mu.Unlock()

	_ = s.conn.Close()
	s.wg.Wait()
	return nil
}

func (s *RTPSession) txLoop() {
	defer s.wg.Done()

	s.mu.RLock()
	ptimeMs := s.ptime
	s.mu.RUnlock()

	ticker := time.NewTicker(time.Duration(ptimeMs) * time.Millisecond)
	defer ticker.Stop()

	nSamples := 80 // 10ms
	if ptimeMs == 20 {
		nSamples = 160 // 20ms
	}

	nextExpectedTime := time.Now()

	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			s.mu.RLock()
			transmitting := s.isTransmitting
			remote := s.remoteAddr
			pt := s.payloadType
			pttType := s.currentPTTType
			pttID := s.currentPTTID
			squ := s.currentSQU
			sqi := s.currentSQI
			src := s.audioSource
			injJitter := s.injJitterMs
			injLoss := s.injLossPct
			tap := s.rawTap
			local := s.localAddr
			s.mu.RUnlock()

			if !transmitting || remote == nil {
				return
			}

			// Artificial packet loss injection
			if injLoss > 0 {
				n, _ := rand.Int(rand.Reader, big.NewInt(100))
				if int(n.Int64()) < injLoss {
					continue // Dropped intentionally
				}
			}

			// Generate audio samples
			var pcmSamples []int16
			if src != nil {
				pcmSamples = src(nSamples)
			} else {
				pcmSamples = make([]int16, nSamples) // Silence
			}

			// Encode audio payload
			var payload []byte
			if pt == codec.PayloadTypePCMA {
				payload = codec.EncodeALaw(pcmSamples)
			} else {
				payload = codec.EncodeULaw(pcmSamples)
			}

			// Build ED-137 Radio Header Extension
			ext := &ed137.RadioHeaderExtension{
				PTTType: pttType,
				Squelch: squ,
				PTTID:   pttID,
				SQI:     sqi,
			}
			extPayload := ext.EncodePayload()

			s.mu.Lock()
			s.seq++
			s.timestamp += uint32(nSamples)
			seq := s.seq
			ts := s.timestamp
			s.mu.Unlock()

			packet := &rtp.Packet{
				Header: rtp.Header{
					Version:          2,
					PayloadType:      pt,
					SequenceNumber:   seq,
					Timestamp:        ts,
					SSRC:             s.ssrc,
					Extension:        true,
					ExtensionProfile: ed137.ProfileED137Radio,
				},
				Payload: payload,
			}
			_ = packet.SetExtension(0, extPayload)

			data, err := packet.Marshal()
			if err != nil {
				continue
			}

			// Artificial jitter delay
			if injJitter > 0 {
				j, _ := rand.Int(rand.Reader, big.NewInt(int64(injJitter)))
				time.Sleep(time.Duration(j.Int64()) * time.Millisecond)
			}

			actualTime := time.Now()
			_, _ = s.conn.WriteToUDP(data, remote)
			if tap != nil && local != nil {
				//nolint:gosec // G115: UDP port fits uint16
				tap(local.IP.String(), uint16(local.Port), remote.IP.String(), uint16(remote.Port), data)
			}
			s.stats.RecordTxPacket(len(payload), nextExpectedTime, actualTime)

			nextExpectedTime = now.Add(time.Duration(ptimeMs) * time.Millisecond)
		}
	}
}

func (s *RTPSession) rxLoop() {
	defer s.wg.Done()

	buf := make([]byte, 2048)

	for {
		select {
		case <-s.ctx.Done():
			return
		default:
			_ = s.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, fromAddr, err := s.conn.ReadFromUDP(buf)
			if err != nil {
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					continue
				}
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}

			arrivalTime := time.Now()
			pktData := make([]byte, n)
			copy(pktData, buf[:n])

			s.mu.Lock()
			s.lastRxAnyTime = arrivalTime
			s.r2sTimedOut = false
			tap := s.rawTap
			local := s.localAddr
			s.mu.Unlock()

			if tap != nil && fromAddr != nil && local != nil {
				//nolint:gosec // G115: UDP port fits uint16
				tap(fromAddr.IP.String(), uint16(fromAddr.Port), local.IP.String(), uint16(local.Port), pktData)
			}

			var packet rtp.Packet
			if err := packet.Unmarshal(pktData); err != nil {
				continue
			}

			// Decode ED-137 Header Extension if present
			var ext *ed137.RadioHeaderExtension
			if packet.Extension && packet.ExtensionProfile == ed137.ProfileED137Radio {
				extData := packet.GetExtension(0)
				if extData != nil {
					ext, _ = ed137.DecodePayload(extData)
					if ext != nil {
						s.stats.SetSQI(ext.SQI)
					}
				}
			}

			// Handle ED-137C R2S Keepalive packets (empty RTP payload, PTT OFF, SQU OFF)
			if len(packet.Payload) == 0 {
				s.stats.IncR2SKeepaliveRx()
				continue
			}

			// Record statistics
			s.stats.RecordRxPacket(packet.SequenceNumber, packet.Timestamp, len(packet.Payload), arrivalTime)

			// Queue into jitter buffer for ordered, time-paced playout
			payloadCopy := make([]byte, len(packet.Payload))
			copy(payloadCopy, packet.Payload)
			s.jitterBuffer.PushWithMeta(packet.SequenceNumber, packet.Timestamp, packet.PayloadType, ext, payloadCopy)
			s.stats.SetJitterDroppedLate(s.jitterBuffer.DroppedLateCount())
		}
	}
}

func (s *RTPSession) playoutLoop() {
	defer s.wg.Done()

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			for {
				pkt := s.jitterBuffer.PopReady()
				if pkt == nil {
					break
				}
				var pcmSamples []int16
				switch pkt.PayloadType {
				case codec.PayloadTypePCMA:
					pcmSamples = codec.DecodeALaw(pkt.Payload)
				case codec.PayloadTypePCMU:
					pcmSamples = codec.DecodeULaw(pkt.Payload)
				}
				if s.handler != nil {
					s.handler(pkt.Ext, pcmSamples, pkt.SequenceNumber)
				}
			}
		}
	}
}

// GenerateRandomSSRC generates a 32-bit random identifier.
func GenerateRandomSSRC() uint32 {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return binary.BigEndian.Uint32(b)
}
