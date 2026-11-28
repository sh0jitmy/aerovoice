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

package conformance

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/media"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
	"github.com/sh0jitmy/aerovoice/internal/sip"
)

// Config defines parameters for executing a headless ED-137C conformance test suite.
type Config struct {
	TargetURI string
	LocalHost string
	Ptime     int
	Timeout   time.Duration
}

// TestCaseResult captures the outcome of an individual conformance check.
type TestCaseResult struct {
	Name       string  `json:"name"`
	Passed     bool    `json:"passed"`
	DurationMs float64 `json:"duration_ms"`
	Detail     string  `json:"detail"`
	Error      string  `json:"error,omitempty"`
}

// SuiteReport summarizes all executed ED-137C conformance test cases.
type SuiteReport struct {
	TargetURI  string           `json:"target_uri"`
	Timestamp  time.Time        `json:"timestamp"`
	Total      int              `json:"total"`
	Passed     int              `json:"passed"`
	Failed     int              `json:"failed"`
	DurationMs float64          `json:"duration_ms"`
	Cases      []TestCaseResult `json:"cases"`
}

type junitTestSuites struct {
	XMLName xml.Name         `xml:"testsuites"`
	Suites  []junitTestSuite `xml:"testsuite"`
}

type junitTestSuite struct {
	Name     string          `xml:"name,attr"`
	Tests    int             `xml:"tests,attr"`
	Failures int             `xml:"failures,attr"`
	Time     string          `xml:"time,attr"`
	Cases    []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	Name      string        `xml:"name,attr"`
	ClassName string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

func allocateFreeUDPPort(host string) (int, error) {
	addr, err := net.ResolveUDPAddr("udp", fmt.Sprintf("%s:0", host))
	if err != nil {
		return 0, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return 0, err
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port, nil
}

// RunSuite executes an automated EUROCAE ED-137C interoperability conformance suite against TargetURI.
func RunSuite(ctx context.Context, cfg Config) (*SuiteReport, error) {
	if cfg.TargetURI == "" {
		return nil, fmt.Errorf("target SIP URI is required")
	}
	if cfg.LocalHost == "" {
		cfg.LocalHost = "127.0.0.1"
	}
	if cfg.Ptime != 10 && cfg.Ptime != 20 {
		cfg.Ptime = 10
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}

	sipPort, err := allocateFreeUDPPort(cfg.LocalHost)
	if err != nil {
		return nil, fmt.Errorf("failed to allocate local SIP port: %w", err)
	}
	rtpPort, err := allocateFreeUDPPort(cfg.LocalHost)
	if err != nil {
		return nil, fmt.Errorf("failed to allocate local RTP port: %w", err)
	}

	node, err := sip.NewSIPNode(sip.SIPNodeConfig{
		Host:          cfg.LocalHost,
		Port:          sipPort,
		UserAgentName: "Aerovoice-Conformance/1.0",
		WG67Version:   ed137.WG67VersionRadio,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to start local SIP node: %w", err)
	}
	defer func() { _ = node.Close() }()

	// Allow local UDP listener goroutine to bind
	time.Sleep(50 * time.Millisecond)

	suiteStart := time.Now()
	report := &SuiteReport{
		TargetURI: cfg.TargetURI,
		Timestamp: suiteStart.UTC(),
		Cases:     make([]TestCaseResult, 0, 5),
	}

	record := func(tc TestCaseResult) {
		report.Total++
		if tc.Passed {
			report.Passed++
		} else {
			report.Failed++
		}
		report.Cases = append(report.Cases, tc)
	}

	// Case 1: SIP OPTIONS Supervision (ED-137C Vol.5)
	{
		t0 := time.Now()
		cctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		rtt, pingErr := node.Ping(cctx, cfg.TargetURI)
		cancel()
		tc := TestCaseResult{
			Name:       "SIP_OPTIONS_SUPERVISION",
			DurationMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		}
		if pingErr != nil {
			tc.Error = pingErr.Error()
		} else {
			tc.Passed = true
			tc.Detail = fmt.Sprintf("200 OK received (RTT: %.2fms)", float64(rtt.Microseconds())/1000.0)
		}
		record(tc)
	}

	// Case 2: SIP INVITE + ED-137C SDP Negotiation (ED-137C Vol.1)
	var activeCall *sip.ActiveCall
	var remoteMedia *sip.SDPMediaInfo
	{
		t0 := time.Now()
		offer, buildErr := sip.BuildED137SDP(cfg.LocalHost, rtpPort, codec.PayloadTypePCMA, cfg.Ptime, sip.RadioSDPOptions{
			SessionType:            "Radio",
			TxRxMode:               "TxRx",
			BSSMethod:              "RSSI",
			R2SKeepAlivePeriod:     200,
			R2SKeepAliveMultiplier: 10,
			SigTime:                1,
		})
		tc := TestCaseResult{Name: "SIP_INVITE_SDP_ED137"}
		if buildErr != nil {
			tc.Error = buildErr.Error()
		} else {
			cctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
			call, ans, callErr := node.Call(cctx, cfg.TargetURI, offer)
			cancel()
			if callErr != nil {
				tc.Error = callErr.Error()
			} else {
				activeCall = call
				parsed, parseErr := sip.ParseRadioSDP(ans)
				if parseErr != nil {
					tc.Error = parseErr.Error()
				} else {
					remoteMedia = parsed
					tc.Passed = true
					tc.Detail = fmt.Sprintf("Session established %s:%d (codec=%s, ptime=%dms, type=%s, bss=%s)",
						parsed.IP, parsed.Port, parsed.CodecName, parsed.Ptime, parsed.SessionType, parsed.BSSMethod)
				}
			}
		}
		tc.DurationMs = float64(time.Since(t0).Microseconds()) / 1000.0
		record(tc)
	}

	// Case 3 & 4: RTP ED-137C PTT Transmission & R2S Keepalive
	var rtpSess *media.RTPSession
	if remoteMedia != nil {
		var rtpErr error
		rtpSess, rtpErr = media.NewRTPSession(media.RTPSessionConfig{
			LocalHost:              cfg.LocalHost,
			LocalPort:              rtpPort,
			RemoteHost:             remoteMedia.IP,
			RemotePort:             remoteMedia.Port,
			PayloadType:            codec.PayloadTypePCMA,
			Ptime:                  cfg.Ptime,
			JitterBufferMs:         20,
			ChannelName:            "Conformance",
			R2SKeepAlivePeriodMs:   40,
			R2SKeepAliveMultiplier: 10,
		})

		// Case 3: RTP PTT TX with ED-137 0x0167 header
		t0 := time.Now()
		tcPTT := TestCaseResult{Name: "RTP_ED137_PTT_TX"}
		if rtpErr != nil {
			tcPTT.Error = rtpErr.Error()
		} else {
			toneGen := media.NewToneGenerator()
			rtpSess.StartTx(ed137.PTTNormal, 1, false, toneGen.Generate1kHzTone)
			time.Sleep(80 * time.Millisecond)
			rtpSess.UpdateTxSignaling(ed137.PTTPriority, 2, false)
			time.Sleep(40 * time.Millisecond)
			rtpSess.StopTx()

			st := rtpSess.Stats()
			if st.PacketsSent > 0 {
				tcPTT.Passed = true
				tcPTT.Detail = fmt.Sprintf("Sent %d ED-137 RTP packets (Normal + Priority PTT)", st.PacketsSent)
			} else {
				tcPTT.Error = "zero RTP packets transmitted"
			}
		}
		tcPTT.DurationMs = float64(time.Since(t0).Microseconds()) / 1000.0
		record(tcPTT)

		// Case 4: ED-137C R2S Keepalive transmission while idle
		t1 := time.Now()
		tcR2S := TestCaseResult{Name: "RTP_R2S_KEEPALIVE"}
		if rtpSess == nil {
			tcR2S.Error = "RTP session unavailable"
		} else {
			time.Sleep(110 * time.Millisecond)
			st := rtpSess.Stats()
			if st.R2SKeepalivesTx > 0 {
				tcR2S.Passed = true
				tcR2S.Detail = fmt.Sprintf("Transmitted %d R2S keepalive packets", st.R2SKeepalivesTx)
			} else {
				tcR2S.Error = "no R2S keepalive packets sent"
			}
		}
		tcR2S.DurationMs = float64(time.Since(t1).Microseconds()) / 1000.0
		record(tcR2S)
	} else {
		record(TestCaseResult{Name: "RTP_ED137_PTT_TX", Error: "skipped: SIP INVITE failed"})
		record(TestCaseResult{Name: "RTP_R2S_KEEPALIVE", Error: "skipped: SIP INVITE failed"})
	}

	if rtpSess != nil {
		_ = rtpSess.Close()
	}

	// Case 5: SIP BYE Teardown
	{
		t0 := time.Now()
		tc := TestCaseResult{Name: "SIP_BYE_TEARDOWN"}
		if activeCall == nil {
			tc.Error = "skipped: no active SIP dialog"
		} else {
			cctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
			byeErr := activeCall.Hangup(cctx)
			cancel()
			if byeErr != nil {
				tc.Error = byeErr.Error()
			} else {
				tc.Passed = true
				tc.Detail = "SIP BYE completed cleanly (200 OK)"
			}
		}
		tc.DurationMs = float64(time.Since(t0).Microseconds()) / 1000.0
		record(tc)
	}

	report.DurationMs = float64(time.Since(suiteStart).Microseconds()) / 1000.0
	return report, nil
}

// WriteJSON encodes the SuiteReport as indented JSON.
func WriteJSON(w io.Writer, r *SuiteReport) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteJUnitXML encodes the SuiteReport in standard JUnit XML format for CI/CD integration.
func WriteJUnitXML(w io.Writer, r *SuiteReport) error {
	cases := make([]junitTestCase, 0, len(r.Cases))
	for _, c := range r.Cases {
		jtc := junitTestCase{
			Name:      c.Name,
			ClassName: "aerovoice.ed137c.conformance",
			Time:      fmt.Sprintf("%.4f", c.DurationMs/1000.0),
		}
		if !c.Passed {
			jtc.Failure = &junitFailure{
				Message: c.Error,
				Body:    c.Detail,
			}
		}
		cases = append(cases, jtc)
	}

	doc := junitTestSuites{
		Suites: []junitTestSuite{
			{
				Name:     "EUROCAE ED-137C Conformance Suite",
				Tests:    r.Total,
				Failures: r.Failed,
				Time:     fmt.Sprintf("%.4f", r.DurationMs/1000.0),
				Cases:    cases,
			},
		},
	}

	if _, err := w.Write([]byte(xml.Header)); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	return enc.Encode(doc)
}
