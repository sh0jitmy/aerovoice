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

package siprec

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"sync"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/sip"
)

// RecordingXML represents RFC 7866 / ED-137C Vol.4 SIPREC metadata XML.
type RecordingXML struct {
	XMLName      xml.Name         `xml:"recording"`
	Xmlns        string           `xml:"xmlns,attr"`
	DataMode     string           `xml:"datamode"`
	Session      SessionXML       `xml:"session"`
	Participants []ParticipantXML `xml:"participant"`
	Stream       StreamXML        `xml:"stream"`
}

// SessionXML describes the communication session being recorded.
type SessionXML struct {
	ID          string `xml:"session_id,attr"`
	Frequency   string `xml:"frequency,omitempty"`
	ChannelName string `xml:"channel_name,omitempty"`
	StartTime   string `xml:"start-time"`
}

// ParticipantXML describes a VCS or GRS participant in the recorded session.
type ParticipantXML struct {
	ID   string `xml:"participant_id,attr"`
	AOR  string `xml:"nameID>aor"`
	Role string `xml:"role,omitempty"`
}

// StreamXML links the RTP media stream label to the session.
type StreamXML struct {
	ID        string `xml:"stream_id,attr"`
	SessionID string `xml:"session_id,attr"`
	Label     string `xml:"label"`
}

// SessionInfo defines parameters for a SIPREC recording session.
type SessionInfo struct {
	SessionID   string
	ChannelName string
	Frequency   string
	LocalURI    string
	PeerURI     string
	StartTime   time.Time
}

// BuildRecordingMetadataXML encodes an RFC 7866 rs-metadata+xml document.
func BuildRecordingMetadataXML(info SessionInfo) ([]byte, error) {
	if info.StartTime.IsZero() {
		info.StartTime = time.Now().UTC()
	}
	doc := RecordingXML{
		Xmlns:    "urn:ietf:params:xml:ns:recording:1",
		DataMode: "complete",
		Session: SessionXML{
			ID:          info.SessionID,
			Frequency:   info.Frequency,
			ChannelName: info.ChannelName,
			StartTime:   info.StartTime.UTC().Format(time.RFC3339),
		},
		Participants: []ParticipantXML{
			{ID: "p-vcs", AOR: info.LocalURI, Role: "VCS"},
			{ID: "p-grs", AOR: info.PeerURI, Role: "GRS"},
		},
		Stream: StreamXML{
			ID:        "stream-1",
			SessionID: info.SessionID,
			Label:     "1",
		},
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	if err := xml.NewEncoder(&buf).Encode(doc); err != nil {
		return nil, fmt.Errorf("failed to marshal SIPREC XML metadata: %w", err)
	}
	return buf.Bytes(), nil
}

// BuildMultipartInviteBody creates a multipart/mixed SIPREC INVITE body containing SDP and rs-metadata+xml.
func BuildMultipartInviteBody(boundary string, sdpBody, metadataXML []byte) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	buf.WriteString("Content-Type: application/sdp\r\n\r\n")
	buf.Write(sdpBody)
	buf.WriteString("\r\n")
	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	buf.WriteString("Content-Type: application/rs-metadata+xml\r\n")
	buf.WriteString("Content-Disposition: recording-session\r\n\r\n")
	buf.Write(metadataXML)
	buf.WriteString("\r\n")
	fmt.Fprintf(&buf, "--%s--\r\n", boundary)
	return buf.Bytes()
}

// Client acts as an ED-137C Vol.4 / RFC 7866 SIPREC Session Recording Client (SRC).
type Client struct {
	mu       sync.Mutex
	sipNode  *sip.SIPNode
	srsURI   string
	sessions map[string]*sip.ActiveCall
}

// NewClient initializes a SIPREC SRC client targeting the specified SRS SIP URI.
func NewClient(sipNode *sip.SIPNode, srsURI string) *Client {
	return &Client{
		sipNode:  sipNode,
		srsURI:   srsURI,
		sessions: make(map[string]*sip.ActiveCall),
	}
}

// StartSession sends a SIPREC INVITE (multipart/mixed SDP + rs-metadata+xml) to the configured SRS.
func (c *Client) StartSession(ctx context.Context, info SessionInfo, sdpOffer []byte) error {
	if c == nil || c.srsURI == "" || c.sipNode == nil {
		return nil
	}

	metaXML, err := BuildRecordingMetadataXML(info)
	if err != nil {
		return err
	}

	const boundary = "sr-bnd"
	body := BuildMultipartInviteBody(boundary, sdpOffer, metaXML)

	call, _, err := c.sipNode.CallWithHeaders(ctx, c.srsURI, body, map[string]string{
		"Content-Type": fmt.Sprintf("multipart/mixed;boundary=%s", boundary),
		"Require":      "siprec",
		"WG67-Version": "recorder.01",
	})
	if err != nil {
		return fmt.Errorf("SIPREC INVITE to SRS %s failed: %w", c.srsURI, err)
	}

	c.mu.Lock()
	c.sessions[info.SessionID] = call
	c.mu.Unlock()
	return nil
}

// StopSession terminates an active SIPREC recording session with BYE.
func (c *Client) StopSession(ctx context.Context, sessionID string) error {
	if c == nil {
		return nil
	}

	c.mu.Lock()
	call, ok := c.sessions[sessionID]
	if ok {
		delete(c.sessions, sessionID)
	}
	c.mu.Unlock()

	if !ok || call == nil {
		return nil
	}
	return call.Hangup(ctx)
}

// ActiveSessionCount returns the number of active SIPREC sessions.
func (c *Client) ActiveSessionCount() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions)
}
