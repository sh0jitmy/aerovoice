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
	"sync"
	"time"
)

type bssCandidate struct {
	sqi        uint8
	squActive  bool
	lastUpdate time.Time
}

// BSSSelector implements EUROCAE ED-137C Best Signal Selection (BSS) across multiple receivers
// sharing the same BSS group, choosing the active receiver with the highest Signal Quality Index (SQI).
type BSSSelector struct {
	mu      sync.RWMutex
	groups  map[string]map[string]*bssCandidate // group -> channelID -> candidate
	winners map[string]string                   // group -> winning channelID
	stale   time.Duration
}

// NewBSSSelector creates a BSSSelector with a stale receiver timeout (default 150ms).
func NewBSSSelector(stale time.Duration) *BSSSelector {
	if stale <= 0 {
		stale = 150 * time.Millisecond
	}
	return &BSSSelector{
		groups:  make(map[string]map[string]*bssCandidate),
		winners: make(map[string]string),
		stale:   stale,
	}
}

// Update records a receiver's current SQU/SQI and returns whether channelID is the selected BSS winner.
func (b *BSSSelector) Update(group, channelID string, squ bool, sqi uint8) bool {
	if group == "" {
		return squ
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	members, ok := b.groups[group]
	if !ok {
		members = make(map[string]*bssCandidate)
		b.groups[group] = members
	}

	members[channelID] = &bssCandidate{
		sqi:        sqi,
		squActive:  squ,
		lastUpdate: now,
	}

	bestID := ""
	bestSQI := uint8(0)
	hasBest := false

	for id, c := range members {
		if !c.squActive || now.Sub(c.lastUpdate) > b.stale {
			continue
		}
		if !hasBest || c.sqi > bestSQI || (c.sqi == bestSQI && id == b.winners[group]) {
			bestID = id
			bestSQI = c.sqi
			hasBest = true
		}
	}

	b.winners[group] = bestID
	return hasBest && bestID == channelID
}

// ClearChannel marks a channel's squelch inactive in its BSS group and recomputes the winner.
func (b *BSSSelector) ClearChannel(group, channelID string) {
	if group == "" {
		return
	}
	b.Update(group, channelID, false, 0)
}

// Winner returns the currently selected winning channelID for the given BSS group (or empty if none).
func (b *BSSSelector) Winner(group string) string {
	if group == "" {
		return ""
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.winners[group]
}
