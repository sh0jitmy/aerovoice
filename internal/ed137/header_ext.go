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

package ed137

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ProfileED137Radio is the Defined By Profile constant for ED-137 Radio (0x0167).
const ProfileED137Radio uint16 = 0x0167

// ED-137C SIP WG67-Version header values.
const (
	WG67VersionRadio = "radio.02"
	WG67VersionPhone = "phone.02"
)

// ED-137C Vol 1 Additional Feature TLV type identifiers.
const (
	FeatureBSS    uint8 = 0x01 // Best Signal Selection (Qidx + Method)
	FeatureCLIMAX uint8 = 0x02 // CLIMAX time delay compensation
	FeatureSELCAL uint8 = 0x03 // SELCAL selective calling
)

// PTTType defines the Push-To-Talk type and priority.
type PTTType uint8

const (
	// PTTOff indicates PTT is not keyed.
	PTTOff PTTType = 0
	// PTTNormal indicates standard PTT transmission.
	PTTNormal PTTType = 1
	// PTTPriority indicates priority PTT transmission.
	PTTPriority PTTType = 2
	// PTTEmergency indicates emergency PTT transmission.
	PTTEmergency PTTType = 3
	// PTTTest indicates test PTT transmission (ED-137C).
	PTTTest PTTType = 4
)

// String returns human-readable name of PTTType.
func (p PTTType) String() string {
	switch p {
	case PTTOff:
		return "OFF"
	case PTTNormal:
		return "Normal"
	case PTTPriority:
		return "Priority"
	case PTTEmergency:
		return "Emergency"
	case PTTTest:
		return "Test"
	default:
		return fmt.Sprintf("Unknown(%d)", p)
	}
}

// PriorityRank returns the arbitration precedence for ED-137C PTT priority comparison.
// Higher value overrides lower value (Emergency > Priority > Normal > Test > OFF).
func (p PTTType) PriorityRank() int {
	switch p {
	case PTTEmergency:
		return 4
	case PTTPriority:
		return 3
	case PTTNormal:
		return 2
	case PTTTest:
		return 1
	default:
		return 0
	}
}

// AdditionalFeature represents an ED-137C Vol 1 Type-Length-Value additional feature block.
type AdditionalFeature struct {
	Type  uint8
	Value []byte
}

// RadioHeaderExtension represents the decoded ED-137 Radio RTP header extension.
type RadioHeaderExtension struct {
	PTTType            PTTType             // 3 bits (0..7)
	Squelch            bool                // 1 bit  (true = carrier detected, false = inactive)
	PTTID              uint8               // 4 bits (0..15)
	SQI                uint8               // Signal Quality Index (0..100)
	SCT                bool                // Simultaneous Transmission indicator (ED-137C)
	PTTMute            bool                // PTT Mute / Summation indicator (ED-137C)
	AdditionalFeatures []AdditionalFeature // Optional ED-137C TLV features (BSS/CLIMAX/SELCAL)
}

// Errors
var (
	ErrPayloadTooShort = errors.New("ED-137 header extension payload too short (< 4 bytes)")
	ErrInvalidProfile  = errors.New("invalid RTP header extension profile (expected 0x0167)")
)

// IsR2SKeepalive reports whether this extension + RTP payload length represents an ED-137C R2S keepalive packet.
func (h *RadioHeaderExtension) IsR2SKeepalive(rtpPayloadLen int) bool {
	return h != nil && h.PTTType == PTTOff && !h.Squelch && rtpPayloadLen == 0
}

// EncodePayload encodes RadioHeaderExtension fields into a 4-byte (or 4-byte aligned extended) extension payload slice.
// This is suitable for pion rtp.Packet.ExtensionPayload.
func (h *RadioHeaderExtension) EncodePayload() []byte {
	hasExt := len(h.AdditionalFeatures) > 0

	// Compute total TLV bytes if any additional features exist
	tlvBytes := 0
	for _, f := range h.AdditionalFeatures {
		tlvBytes += 2 + len(f.Value)
	}

	totalLen := 4
	if hasExt {
		// Pad to 32-bit word boundary per RFC 3550 Section 5.3.1
		totalLen = ((4 + tlvBytes + 3) / 4) * 4
	}
	buf := make([]byte, totalLen)

	// Byte 0: [PTTType (3 bits)] [Squelch (1 bit)] [PTTID (4 bits)]
	byte0 := (uint8(h.PTTType)&0x07)<<5 | (boolToBit(h.Squelch)&0x01)<<4 | (h.PTTID & 0x0F)
	buf[0] = byte0

	// Byte 1: SQI (Signal Quality Index 0..100)
	buf[1] = h.SQI

	// Byte 2: [SCT (1 bit)] [PTTMute (1 bit)] [X (1 bit)] [Reserved (5 bits)]
	buf[2] = (boolToBit(h.SCT)&0x01)<<7 | (boolToBit(h.PTTMute)&0x01)<<6 | (boolToBit(hasExt)&0x01)<<5

	// Encode Additional Feature TLVs starting at byte 4
	if hasExt {
		offset := 4
		for _, f := range h.AdditionalFeatures {
			buf[offset] = f.Type
			//nolint:gosec // G115: TLV length bounded to single byte
			buf[offset+1] = uint8(len(f.Value))
			copy(buf[offset+2:], f.Value)
			offset += 2 + len(f.Value)
		}
	}

	return buf
}

// DecodePayload decodes RadioHeaderExtension from a 4-byte (or longer) extension payload.
func DecodePayload(payload []byte) (*RadioHeaderExtension, error) {
	if len(payload) < 4 {
		return nil, ErrPayloadTooShort
	}

	byte0 := payload[0]
	pttType := PTTType((byte0 >> 5) & 0x07)
	squelch := ((byte0 >> 4) & 0x01) == 1
	pttID := byte0 & 0x0F
	sqi := payload[1]
	flags := payload[2]
	sct := ((flags >> 7) & 0x01) == 1
	pttMute := ((flags >> 6) & 0x01) == 1
	hasExt := ((flags >> 5) & 0x01) == 1

	ext := &RadioHeaderExtension{
		PTTType: pttType,
		Squelch: squelch,
		PTTID:   pttID,
		SQI:     sqi,
		SCT:     sct,
		PTTMute: pttMute,
	}

	if hasExt && len(payload) > 4 {
		rem := payload[4:]
		for len(rem) >= 2 {
			fType := rem[0]
			fLen := int(rem[1])
			if fType == 0 && fLen == 0 {
				break // Padding reached
			}
			rem = rem[2:]
			if fLen > len(rem) {
				break
			}
			val := make([]byte, fLen)
			copy(val, rem[:fLen])
			ext.AdditionalFeatures = append(ext.AdditionalFeatures, AdditionalFeature{
				Type:  fType,
				Value: val,
			})
			rem = rem[fLen:]
		}
	}

	return ext, nil
}

// EncodeFullExtension encodes full RFC 3550 Section 5.3.1 extension header:
// 2 bytes: Profile (0x0167)
// 2 bytes: Length in 32-bit words
// N*4 bytes: Payload
func (h *RadioHeaderExtension) EncodeFullExtension() []byte {
	payload := h.EncodePayload()
	//nolint:gosec // G115: extension payload length in 32-bit words fits uint16
	words := uint16(len(payload) / 4)
	buf := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint16(buf[0:2], ProfileED137Radio)
	binary.BigEndian.PutUint16(buf[2:4], words)
	copy(buf[4:], payload)
	return buf
}

// DecodeFullExtension decodes from full 8-byte (or longer) extension block.
func DecodeFullExtension(data []byte) (*RadioHeaderExtension, error) {
	if len(data) < 8 {
		return nil, ErrPayloadTooShort
	}

	profile := binary.BigEndian.Uint16(data[0:2])
	if profile != ProfileED137Radio {
		return nil, fmt.Errorf("%w: got 0x%04x", ErrInvalidProfile, profile)
	}

	lengthWords := binary.BigEndian.Uint16(data[2:4])
	if lengthWords < 1 {
		return nil, ErrPayloadTooShort
	}

	payloadLen := int(lengthWords) * 4
	if payloadLen < 4 || payloadLen > len(data)-4 {
		return nil, ErrPayloadTooShort
	}

	payload := make([]byte, payloadLen)
	copy(payload, data[4:])
	return DecodePayload(payload)
}

func boolToBit(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}
