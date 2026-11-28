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

package pcap

import (
	"fmt"
	"sync"
	"time"
)

// LiveCaptureStatus reports the current state of an in-memory live PCAP capture.
type LiveCaptureStatus struct {
	Active      bool      `json:"active"`
	PacketCount int       `json:"packet_count"`
	MaxPackets  int       `json:"max_packets"`
	StartedAt   time.Time `json:"started_at"`
}

// LiveCapture records SIP/RTP UDP payloads into a bounded ring buffer and exports standard PCAP files.
type LiveCapture struct {
	mu         sync.RWMutex
	active     bool
	maxPackets int
	startedAt  time.Time
	frames     [][]byte
	timestamps []time.Time
}

// NewLiveCapture initializes a LiveCapture buffer with a maximum packet capacity.
func NewLiveCapture(maxPackets int) *LiveCapture {
	if maxPackets <= 0 {
		maxPackets = 5000
	}
	return &LiveCapture{
		maxPackets: maxPackets,
		frames:     make([][]byte, 0, 256),
		timestamps: make([]time.Time, 0, 256),
	}
}

// Start resets any previous capture and begins recording incoming/outgoing packets.
func (c *LiveCapture) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = true
	c.startedAt = time.Now()
	c.frames = make([][]byte, 0, 256)
	c.timestamps = make([]time.Time, 0, 256)
}

// Stop halts packet recording while keeping captured frames available for export/analysis.
func (c *LiveCapture) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = false
}

// IsActive returns whether live capture is currently recording.
func (c *LiveCapture) IsActive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}

// RecordUDP encapsulates and stores a UDP packet if capture is active.
func (c *LiveCapture) RecordUDP(srcIP string, srcPort uint16, dstIP string, dstPort uint16, payload []byte) {
	c.mu.RLock()
	active := c.active
	c.mu.RUnlock()
	if !active || len(payload) == 0 {
		return
	}

	frame, err := EncapsulateUDPFrame(srcIP, srcPort, dstIP, dstPort, payload)
	if err != nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active {
		return
	}
	if len(c.frames) >= c.maxPackets {
		c.frames = c.frames[1:]
		c.timestamps = c.timestamps[1:]
	}
	c.frames = append(c.frames, frame)
	c.timestamps = append(c.timestamps, time.Now())
}

// Status returns a snapshot of the live capture state.
func (c *LiveCapture) Status() LiveCaptureStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return LiveCaptureStatus{
		Active:      c.active,
		PacketCount: len(c.frames),
		MaxPackets:  c.maxPackets,
		StartedAt:   c.startedAt,
	}
}

// ExportPCAP serializes captured frames into a Wireshark-compatible PCAP binary.
func (c *LiveCapture) ExportPCAP() ([]byte, error) {
	c.mu.RLock()
	framesCopy := make([][]byte, len(c.frames))
	copy(framesCopy, c.frames)
	tsCopy := make([]time.Time, len(c.timestamps))
	copy(tsCopy, c.timestamps)
	c.mu.RUnlock()

	if len(framesCopy) == 0 {
		return nil, fmt.Errorf("no packets captured yet")
	}
	return BuildPCAPFromPackets(framesCopy, tsCopy)
}
