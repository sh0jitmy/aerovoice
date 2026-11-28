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
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
)

// ActiveCall represents an established SIP dialog.
type ActiveCall struct {
	CallID    string
	TargetURI string
	Dialog    *sipgo.DialogClientSession
	node      *SIPNode
}

// Hangup terminates the call with a BYE request.
func (c *ActiveCall) Hangup(ctx context.Context) error {
	if c.Dialog != nil {
		return c.Dialog.Bye(ctx)
	}
	return nil
}

// RawSIPTap captures SIP signaling messages for live PCAP export.
type RawSIPTap func(srcIP string, srcPort uint16, dstIP string, dstPort uint16, payload []byte)

// SIPNodeConfig holds configuration for a local SIP endpoint.
type SIPNodeConfig struct {
	Host          string
	Port          int
	Transport     string // "udp" (default), "tcp", "tls"
	TLSCertFile   string
	TLSKeyFile    string
	UserAgentName string
	WG67Version   string // Default: "radio.02"
	SendRinging   bool   // Send 180 Ringing provisional response before OnInvite returns
	OnInvite      func(caller string, recipient string, callID string, sdpOffer []byte) ([]byte, error)
	OnBye         func(callID string)
	OnOptions     func(caller string) bool // true to respond 200 OK, false for silent drop
	OnRawSIP      RawSIPTap
}

// SIPNode encapsulates SIP UAS server and UAC client.
type SIPNode struct {
	cfg        SIPNodeConfig
	ua         *sipgo.UserAgent
	client     *sipgo.Client
	server     *sipgo.Server
	contactHdr sip.ContactHeader
	dialogs    *sipgo.DialogClientCache

	mu              sync.RWMutex
	silentDrop      bool // For fault simulation
	optionsCount    uint64
	lastOptionsTime time.Time
	activeCalls     map[string]*ActiveCall
	rawTap          RawSIPTap

	ctx    context.Context
	cancel context.CancelFunc
}

// NewSIPNode initializes a SIPNode on the specified host and port.
func NewSIPNode(cfg SIPNodeConfig) (*SIPNode, error) {
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.UserAgentName == "" {
		cfg.UserAgentName = "Aerovoice-ED137/1.0"
	}
	if cfg.Transport == "" {
		cfg.Transport = "udp"
	}
	cfg.Transport = strings.ToLower(cfg.Transport)
	if cfg.WG67Version == "" {
		cfg.WG67Version = ed137.WG67VersionRadio
	}

	var tlsConf *tls.Config
	if cfg.Transport == "tls" {
		if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" {
			return nil, fmt.Errorf("SIP TLS transport requires tls_cert_file and tls_key_file")
		}
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load SIP TLS keypair: %w", err)
		}
		tlsConf = &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
	}

	ua, err := sipgo.NewUA(
		sipgo.WithUserAgent(cfg.UserAgentName),
		sipgo.WithUserAgentHostname(cfg.Host),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create SIP UserAgent: %w", err)
	}

	client, err := sipgo.NewClient(ua)
	if err != nil {
		return nil, fmt.Errorf("failed to create SIP client: %w", err)
	}

	server, err := sipgo.NewServer(ua)
	if err != nil {
		return nil, fmt.Errorf("failed to create SIP server: %w", err)
	}

	contactHdr := sip.ContactHeader{
		Address: sip.Uri{
			User: "radio",
			Host: cfg.Host,
			Port: cfg.Port,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())

	node := &SIPNode{
		cfg:         cfg,
		ua:          ua,
		client:      client,
		server:      server,
		contactHdr:  contactHdr,
		dialogs:     sipgo.NewDialogClientCache(client, contactHdr),
		activeCalls: make(map[string]*ActiveCall),
		rawTap:      cfg.OnRawSIP,
		ctx:         ctx,
		cancel:      cancel,
	}

	// Register server request handlers
	server.OnInvite(node.handleInvite)
	server.OnBye(node.handleBye)
	server.OnAck(node.handleAck)
	server.OnOptions(node.handleOptions)

	// Start listening on configured transport
	listenAddr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	go func() {
		var listenErr error
		if cfg.Transport == "tls" {
			listenErr = server.ListenAndServeTLS(ctx, "tls", listenAddr, tlsConf)
		} else {
			listenErr = server.ListenAndServe(ctx, cfg.Transport, listenAddr)
		}
		if listenErr != nil && !errors.Is(listenErr, net.ErrClosed) {
			slog.Debug("SIP server stopped", "addr", listenAddr, "transport", cfg.Transport, "error", listenErr)
		}
	}()

	return node, nil
}

// SetRawTap sets or updates the live PCAP signaling tap.
func (n *SIPNode) SetRawTap(tap RawSIPTap) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rawTap = tap
}

func (n *SIPNode) emitTap(srcIP string, srcPort int, dstIP string, dstPort int, payload []byte) {
	n.mu.RLock()
	tap := n.rawTap
	n.mu.RUnlock()
	if tap != nil && len(payload) > 0 {
		//nolint:gosec // G115: SIP port fits uint16
		tap(srcIP, uint16(srcPort), dstIP, uint16(dstPort), payload)
	}
}

// Call sends SIP INVITE with ED-137C WG67-Version header and SDP offer, awaits 200 OK + SDP answer, and returns ActiveCall.
func (n *SIPNode) Call(ctx context.Context, targetURIStr string, sdpOffer []byte) (*ActiveCall, []byte, error) {
	return n.CallWithHeaders(ctx, targetURIStr, sdpOffer, map[string]string{
		"Content-Type": "application/sdp",
		"WG67-Version": n.cfg.WG67Version,
		"Subject":      "radio",
		"Priority":     "normal",
	})
}

// CallWithHeaders sends a SIP INVITE with custom headers (used for ED-137C Radio, Telephony, and SIPREC).
func (n *SIPNode) CallWithHeaders(ctx context.Context, targetURIStr string, body []byte, extraHeaders map[string]string) (*ActiveCall, []byte, error) {
	var targetURI sip.Uri
	if err := sip.ParseUri(targetURIStr, &targetURI); err != nil {
		return nil, nil, fmt.Errorf("invalid target URI %s: %w", targetURIStr, err)
	}

	hdrs := make([]sip.Header, 0, len(extraHeaders))
	for k, v := range extraHeaders {
		hdrs = append(hdrs, sip.NewHeader(k, v))
	}

	dialog, err := n.dialogs.Invite(ctx, targetURI, body, hdrs...)
	if err != nil {
		return nil, nil, fmt.Errorf("SIP INVITE failed to %s: %w", targetURIStr, err)
	}
	if dialog.InviteRequest != nil {
		n.emitTap(n.cfg.Host, n.cfg.Port, targetURI.Host, targetURI.Port, []byte(dialog.InviteRequest.String()))
	}

	// Wait for 200 OK answer
	if err := dialog.WaitAnswer(ctx, sipgo.AnswerOptions{}); err != nil {
		return nil, nil, fmt.Errorf("failed to receive 200 OK: %w", err)
	}
	if dialog.InviteResponse != nil {
		n.emitTap(targetURI.Host, targetURI.Port, n.cfg.Host, n.cfg.Port, []byte(dialog.InviteResponse.String()))
	}

	// Send ACK to establish dialog
	if err := dialog.Ack(ctx); err != nil {
		return nil, nil, fmt.Errorf("failed to send ACK: %w", err)
	}

	var sdpAnswer []byte
	if dialog.InviteResponse != nil {
		sdpAnswer = dialog.InviteResponse.Body()
	}
	callID := dialog.ID

	activeCall := &ActiveCall{
		CallID:    callID,
		TargetURI: targetURIStr,
		Dialog:    dialog,
		node:      n,
	}

	n.mu.Lock()
	n.activeCalls[callID] = activeCall
	n.mu.Unlock()

	return activeCall, sdpAnswer, nil
}

// Ping sends SIP OPTIONS to targetURI and measures round-trip time (RTT).
func (n *SIPNode) Ping(ctx context.Context, targetURIStr string) (rtt time.Duration, retErr error) {
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("options panic recovered: %v", r)
		}
	}()

	var targetURI sip.Uri
	if err := sip.ParseUri(targetURIStr, &targetURI); err != nil {
		return 0, fmt.Errorf("invalid ping URI: %w", err)
	}

	req := sip.NewRequest(sip.OPTIONS, targetURI)
	req.AppendHeader(sip.NewHeader("Contact", n.contactHdr.Value()))
	req.AppendHeader(sip.NewHeader("WG67-Version", n.cfg.WG67Version))
	n.emitTap(n.cfg.Host, n.cfg.Port, targetURI.Host, targetURI.Port, []byte(req.String()))

	start := time.Now()
	tx, err := n.client.TransactionRequest(ctx, req)
	if err != nil {
		return 0, fmt.Errorf("failed to send OPTIONS: %w", err)
	}

	select {
	case res := <-tx.Responses():
		if res != nil {
			n.emitTap(targetURI.Host, targetURI.Port, n.cfg.Host, n.cfg.Port, []byte(res.String()))
		}
		if res != nil && res.StatusCode == sip.StatusOK {
			return time.Since(start), nil
		}
		if res != nil {
			return 0, fmt.Errorf("options responded with %d %s", res.StatusCode, res.Reason)
		}
		return 0, errors.New("options response was nil")
	case <-tx.Done():
		return 0, errors.New("options transaction done")
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// SetSilentDrop sets simulation mode to ignore OPTIONS requests (Supervision fault test).
func (n *SIPNode) SetSilentDrop(drop bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.silentDrop = drop
}

// OptionsStats returns count and time of last answered OPTIONS.
func (n *SIPNode) OptionsStats() (uint64, time.Time) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.optionsCount, n.lastOptionsTime
}

// Transport returns the configured SIP transport protocol (udp, tcp, or tls).
func (n *SIPNode) Transport() string {
	return n.cfg.Transport
}

// Close gracefully stops the SIP node.
func (n *SIPNode) Close() error {
	n.cancel()
	_ = n.server.Close()
	_ = n.client.Close()
	return nil
}

func (n *SIPNode) handleInvite(req *sip.Request, tx sip.ServerTransaction) {
	callID := req.CallID().Value()
	caller := req.From().Address.String()
	recipient := req.Recipient.String()
	sdpOffer := req.Body()

	n.emitTap(req.Source(), 0, n.cfg.Host, n.cfg.Port, []byte(req.String()))

	if n.cfg.SendRinging {
		ringing := sip.NewResponseFromRequest(req, sip.StatusRinging, "Ringing", nil)
		ringing.AppendHeader(sip.NewHeader("WG67-Version", n.cfg.WG67Version))
		_ = tx.Respond(ringing)
	}

	var sdpAnswer []byte
	var err error

	if n.cfg.OnInvite != nil {
		sdpAnswer, err = n.cfg.OnInvite(caller, recipient, callID, sdpOffer)
	}

	if err != nil {
		res := sip.NewResponseFromRequest(req, sip.StatusBusyHere, "Busy Here / Rejected", nil)
		_ = tx.Respond(res)
		return
	}

	res := sip.NewResponseFromRequest(req, sip.StatusOK, "OK", sdpAnswer)
	res.AppendHeader(sip.NewHeader("Content-Type", "application/sdp"))
	res.AppendHeader(sip.NewHeader("Contact", n.contactHdr.Value()))
	res.AppendHeader(sip.NewHeader("WG67-Version", n.cfg.WG67Version))
	n.emitTap(n.cfg.Host, n.cfg.Port, req.Source(), 0, []byte(res.String()))
	_ = tx.Respond(res)
}

func (n *SIPNode) handleBye(req *sip.Request, tx sip.ServerTransaction) {
	callID := req.CallID().Value()
	n.emitTap(req.Source(), 0, n.cfg.Host, n.cfg.Port, []byte(req.String()))
	if n.cfg.OnBye != nil {
		n.cfg.OnBye(callID)
	}

	n.mu.Lock()
	delete(n.activeCalls, callID)
	n.mu.Unlock()

	res := sip.NewResponseFromRequest(req, sip.StatusOK, "OK", nil)
	_ = tx.Respond(res)
}

func (n *SIPNode) handleAck(req *sip.Request, tx sip.ServerTransaction) {
	// ACK received; dialog is now confirmed
}

func (n *SIPNode) handleOptions(req *sip.Request, tx sip.ServerTransaction) {
	n.mu.Lock()
	silent := n.silentDrop
	n.optionsCount++
	n.lastOptionsTime = time.Now()
	n.mu.Unlock()

	if silent {
		return // Drop silently to simulate network timeout / crash
	}

	if n.cfg.OnOptions != nil && !n.cfg.OnOptions(req.From().Address.String()) {
		return
	}

	res := sip.NewResponseFromRequest(req, sip.StatusOK, "OK", nil)
	res.AppendHeader(sip.NewHeader("Contact", n.contactHdr.Value()))
	res.AppendHeader(sip.NewHeader("WG67-Version", n.cfg.WG67Version))
	_ = tx.Respond(res)
}
