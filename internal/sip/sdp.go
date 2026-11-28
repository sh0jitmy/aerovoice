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
	"fmt"
	"strconv"
	"strings"

	"github.com/pion/sdp/v3"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
)

// RadioSDPOptions defines EUROCAE ED-137C Vol 1/2 SDP attributes.
type RadioSDPOptions struct {
	SessionType            string // "Radio" (default) or "Phone"
	TxRxMode               string // "TxRx" (default), "Rx", "Tx"
	BSSMethod              string // "RSSI" (default), "C/N", "PSD"
	R2SKeepAlivePeriod     int    // ms, default 200
	R2SKeepAliveMultiplier int    // count, default 10
	FrequencyID            string // e.g., "118.100"
	SigTime                int    // default 1
	SRTP                   bool   // true emits RTP/SAVP + a=crypto
	SRTPCryptoKey          string // base64 key material when SRTP is true
}

// SDPMediaInfo contains extracted media and ED-137C parameters from SDP.
type SDPMediaInfo struct {
	IP                     string
	Port                   int
	PayloadType            uint8
	CodecName              string
	SampleRate             int
	Ptime                  int
	SessionType            string
	TxRxMode               string
	BSSMethod              string
	R2SKeepAlivePeriod     int
	R2SKeepAliveMultiplier int
	FrequencyID            string
	SigTime                int
	SRTP                   bool
	SRTPCrypto             string
}

// BuildRadioSDP constructs an RFC 4566 / ED-137C SDP offer/answer for ED-137 Radio or Telephone.
func BuildRadioSDP(originIP string, rtpPort int, payloadType uint8, ptime int) ([]byte, error) {
	return BuildED137SDP(originIP, rtpPort, payloadType, ptime, RadioSDPOptions{
		SessionType:            "Radio",
		TxRxMode:               "TxRx",
		BSSMethod:              "RSSI",
		R2SKeepAlivePeriod:     200,
		R2SKeepAliveMultiplier: 10,
		SigTime:                1,
	})
}

// BuildED137SDP constructs a full EUROCAE ED-137C compliant SDP offer/answer.
func BuildED137SDP(originIP string, rtpPort int, payloadType uint8, ptime int, opts RadioSDPOptions) ([]byte, error) {
	codecName := "PCMA"
	if payloadType == codec.PayloadTypePCMU {
		codecName = "PCMU"
	}
	if ptime != 10 && ptime != 20 {
		ptime = 10
	}
	if opts.SessionType == "" {
		opts.SessionType = "Radio"
	}
	if opts.TxRxMode == "" {
		opts.TxRxMode = "TxRx"
	}
	if opts.BSSMethod == "" {
		opts.BSSMethod = "RSSI"
	}
	if opts.R2SKeepAlivePeriod <= 0 {
		opts.R2SKeepAlivePeriod = 200
	}
	if opts.R2SKeepAliveMultiplier <= 0 {
		opts.R2SKeepAliveMultiplier = 10
	}
	if opts.SigTime <= 0 {
		opts.SigTime = 1
	}

	ptStr := strconv.Itoa(int(payloadType))
	protos := []string{"RTP", "AVP"}
	if opts.SRTP {
		protos = []string{"RTP", "SAVP"}
	}

	attrs := []sdp.Attribute{
		{Key: "rtpmap", Value: fmt.Sprintf("%s %s/8000", ptStr, codecName)},
		{Key: "ptime", Value: strconv.Itoa(ptime)},
		{Key: "type", Value: opts.SessionType},
		{Key: "txrxmode", Value: opts.TxRxMode},
		{Key: "bss", Value: opts.BSSMethod},
		{Key: "R2S-KeepAlivePeriod", Value: strconv.Itoa(opts.R2SKeepAlivePeriod)},
		{Key: "R2S-KeepAliveMultiplier", Value: strconv.Itoa(opts.R2SKeepAliveMultiplier)},
		{Key: "sigtime", Value: strconv.Itoa(opts.SigTime)},
		{Key: "sendrecv"},
	}
	if opts.FrequencyID != "" {
		attrs = append(attrs, sdp.Attribute{Key: "fid", Value: opts.FrequencyID})
	}
	if opts.SRTP {
		keyMat := opts.SRTPCryptoKey
		if keyMat == "" {
			keyMat = "d0RmdmcmVCspeEc3QGZiNWpVLFJhQX1cfHAwJSoj"
		}
		attrs = append(attrs, sdp.Attribute{
			Key:   "crypto",
			Value: fmt.Sprintf("1 AES_CM_128_HMAC_SHA1_80 inline:%s", keyMat),
		})
	}

	session := sdp.SessionDescription{
		Version: 0,
		Origin: sdp.Origin{
			Username:       "-",
			SessionID:      123456,
			SessionVersion: 1,
			NetworkType:    "IN",
			AddressType:    "IP4",
			UnicastAddress: originIP,
		},
		SessionName: "ED-137 Radio Voice Session",
		ConnectionInformation: &sdp.ConnectionInformation{
			NetworkType: "IN",
			AddressType: "IP4",
			Address:     &sdp.Address{Address: originIP},
		},
		TimeDescriptions: []sdp.TimeDescription{
			{
				Timing: sdp.Timing{StartTime: 0, StopTime: 0},
			},
		},
		MediaDescriptions: []*sdp.MediaDescription{
			{
				MediaName: sdp.MediaName{
					Media:   "audio",
					Port:    sdp.RangedPort{Value: rtpPort},
					Protos:  protos,
					Formats: []string{ptStr},
				},
				Attributes: attrs,
			},
		},
	}

	return session.Marshal()
}

// ParseRadioSDP parses SDP text and extracts audio transport and ED-137C parameters.
func ParseRadioSDP(sdpBytes []byte) (*SDPMediaInfo, error) {
	var session sdp.SessionDescription
	if err := session.Unmarshal(sdpBytes); err != nil {
		return nil, fmt.Errorf("failed to unmarshal SDP: %w", err)
	}

	info := &SDPMediaInfo{
		IP:                     "127.0.0.1",
		PayloadType:            codec.PayloadTypePCMA,
		CodecName:              "PCMA",
		SampleRate:             8000,
		Ptime:                  10,
		SessionType:            "Radio",
		TxRxMode:               "TxRx",
		BSSMethod:              "RSSI",
		R2SKeepAlivePeriod:     200,
		R2SKeepAliveMultiplier: 10,
		SigTime:                1,
	}

	if session.ConnectionInformation != nil && session.ConnectionInformation.Address != nil {
		info.IP = session.ConnectionInformation.Address.Address
	} else if session.Origin.UnicastAddress != "" {
		info.IP = session.Origin.UnicastAddress
	}

	for _, media := range session.MediaDescriptions {
		if media.MediaName.Media == "audio" {
			info.Port = media.MediaName.Port.Value
			for _, proto := range media.MediaName.Protos {
				if strings.EqualFold(proto, "SAVP") {
					info.SRTP = true
				}
			}

			if len(media.MediaName.Formats) > 0 {
				if pt, err := strconv.Atoi(media.MediaName.Formats[0]); err == nil && pt >= 0 && pt <= 127 {
					//nolint:gosec // G115: standard RTP payload type (0-127)
					info.PayloadType = uint8(pt)
					if info.PayloadType == codec.PayloadTypePCMU {
						info.CodecName = "PCMU"
					}
				}
			}

			for _, attr := range media.Attributes {
				switch attr.Key {
				case "ptime":
					if ptVal, err := strconv.Atoi(attr.Value); err == nil && ptVal > 0 {
						info.Ptime = ptVal
					}
				case "rtpmap":
					parts := strings.Fields(attr.Value)
					if len(parts) >= 2 {
						codecParts := strings.Split(parts[1], "/")
						if len(codecParts) >= 1 {
							info.CodecName = codecParts[0]
						}
					}
				case "type":
					info.SessionType = attr.Value
				case "txrxmode":
					info.TxRxMode = attr.Value
				case "bss":
					info.BSSMethod = attr.Value
				case "R2S-KeepAlivePeriod":
					if v, err := strconv.Atoi(attr.Value); err == nil && v > 0 {
						info.R2SKeepAlivePeriod = v
					}
				case "R2S-KeepAliveMultiplier":
					if v, err := strconv.Atoi(attr.Value); err == nil && v > 0 {
						info.R2SKeepAliveMultiplier = v
					}
				case "fid":
					info.FrequencyID = attr.Value
				case "sigtime":
					if v, err := strconv.Atoi(attr.Value); err == nil && v > 0 {
						info.SigTime = v
					}
				case "crypto":
					info.SRTP = true
					info.SRTPCrypto = attr.Value
				}
			}
			return info, nil
		}
	}

	return nil, fmt.Errorf("no audio media description found in SDP")
}
