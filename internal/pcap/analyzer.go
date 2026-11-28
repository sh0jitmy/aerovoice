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
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcapgo"
	"github.com/pion/rtp/v2"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/media"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
)

// PacketDetail represents a single dissected packet for display in Wireshark-like table.
type PacketDetail struct {
	Index       int       `json:"index"`
	TimeOffsetS float64   `json:"time_offset_s"`
	Timestamp   time.Time `json:"timestamp"`
	Protocol    string    `json:"protocol"` // "SIP" or "RTP"
	SrcAddr     string    `json:"src_addr"`
	DstAddr     string    `json:"dst_addr"`
	Seq         uint16    `json:"seq"`
	SSRC        uint32    `json:"ssrc"`
	PTT         string    `json:"ptt"` // "OFF", "Normal (ID:1)", etc.
	Squelch     bool      `json:"squelch"`
	SQI         uint8     `json:"sqi"`
	JitterMs    float64   `json:"jitter_ms"`
	Info        string    `json:"info"`
}

// TimelineSpan records when PTT or Squelch was active.
type TimelineSpan struct {
	Type   string  `json:"type"` // "PTT", "SQU", "SIP"
	StartS float64 `json:"start_s"`
	EndS   float64 `json:"end_s"`
	Label  string  `json:"label"`
}

// AnalysisReport contains all extracted information from a PCAP or PCAPNG file.
type AnalysisReport struct {
	FileName        string         `json:"file_name"`
	Format          string         `json:"format"` // "pcap" or "pcapng"
	TotalPackets    int            `json:"total_packets"`
	RTPPackets      int            `json:"rtp_packets"`
	SIPPackets      int            `json:"sip_packets"`
	R2SPackets      int            `json:"r2s_packets"`
	DurationS       float64        `json:"duration_s"`
	DurationStr     string         `json:"duration_str"`
	CodecName       string         `json:"codec_name"`
	MaxJitterMs     float64        `json:"max_jitter_ms"`
	AvgJitterMs     float64        `json:"avg_jitter_ms"`
	PacketsLost     uint64         `json:"packets_lost"`
	LossRatePct     float64        `json:"loss_rate_pct"`
	AvgSQI          float64        `json:"avg_sqi"`
	Timeline        []TimelineSpan `json:"timeline"`
	Packets         []PacketDetail `json:"packets"`
	RestoredWAVData []byte         `json:"-"` // Restored audio for browser playback
}

type packetSource interface {
	ReadPacketData() ([]byte, gopacket.CaptureInfo, error)
	LinkType() layers.LinkType
}

// openPacketSource detects PCAPNG vs legacy PCAP via magic header bytes.
func openPacketSource(r io.Reader) (packetSource, string, error) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(4)
	if err != nil {
		return nil, "", fmt.Errorf("failed to inspect capture header: %w", err)
	}
	// PCAPNG Section Header Block magic is 0x0A0D0D0A
	if binary.BigEndian.Uint32(magic) == 0x0a0d0d0a {
		ngReader, ngErr := pcapgo.NewNgReader(br, pcapgo.DefaultNgReaderOptions)
		if ngErr != nil {
			return nil, "", fmt.Errorf("failed to open PCAPNG reader: %w", ngErr)
		}
		return ngReader, "pcapng", nil
	}
	pcapReader, err := pcapgo.NewReader(br)
	if err != nil {
		return nil, "", fmt.Errorf("failed to open PCAP reader: %w", err)
	}
	return pcapReader, "pcap", nil
}

func linkTypeToDecoder(lt layers.LinkType) gopacket.Decoder {
	switch lt {
	case layers.LinkTypeEthernet:
		return layers.LayerTypeEthernet
	case layers.LinkTypeLoop:
		return layers.LayerTypeLoopback
	case layers.LinkTypeNull:
		return layers.LayerTypeLoopback
	case layers.LinkTypeLinuxSLL:
		return layers.LayerTypeLinuxSLL
	case layers.LinkTypeRaw, layers.LinkTypeIPv4:
		return layers.LayerTypeIPv4
	case layers.LinkTypeIPv6:
		return layers.LayerTypeIPv6
	default:
		return layers.LayerTypeEthernet
	}
}

// AnalyzePCAP reads a PCAP or PCAPNG stream and produces an AnalysisReport (Pure Go, no libpcap).
func AnalyzePCAP(reader io.Reader, fileName string) (*AnalysisReport, error) {
	src, format, err := openPacketSource(reader)
	if err != nil {
		return nil, err
	}

	report := &AnalysisReport{
		FileName: fileName,
		Format:   format,
		Timeline: make([]TimelineSpan, 0),
		Packets:  make([]PacketDetail, 0),
	}

	decoder := linkTypeToDecoder(src.LinkType())

	var firstPktTime time.Time
	var lastPktTime time.Time
	var pcmSamples []int16
	var lastTransit float64
	var hasPreviousRx bool
	var currentJitter float64
	var totalJitter float64
	var jitterSamples int
	var totalSQI int
	var sqiCount int

	var lastSeq uint16
	var hasSeq bool

	var activePTTSpan *TimelineSpan
	var activeSQUSpan *TimelineSpan

	pktIdx := 0

	for {
		data, ci, err := src.ReadPacketData()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("error reading packet #%d: %w", pktIdx+1, err)
		}

		pktIdx++
		pktTime := ci.Timestamp
		if firstPktTime.IsZero() {
			firstPktTime = pktTime
		}
		lastPktTime = pktTime
		offsetS := pktTime.Sub(firstPktTime).Seconds()

		// Decode packet layers using detected link type (supports Ethernet, macOS Loopback, Linux SLL, Raw IP)
		packet := gopacket.NewPacket(data, decoder, gopacket.Default)
		udpLayer := packet.Layer(layers.LayerTypeUDP)
		if udpLayer == nil {
			continue
		}

		srcAddr := "unknown"
		dstAddr := "unknown"
		if ipLayer := packet.Layer(layers.LayerTypeIPv4); ipLayer != nil {
			ip, _ := ipLayer.(*layers.IPv4)
			srcAddr = ip.SrcIP.String()
			dstAddr = ip.DstIP.String()
		} else if ip6Layer := packet.Layer(layers.LayerTypeIPv6); ip6Layer != nil {
			ip6, _ := ip6Layer.(*layers.IPv6)
			srcAddr = ip6.SrcIP.String()
			dstAddr = ip6.DstIP.String()
		}

		udp, _ := udpLayer.(*layers.UDP)
		payload := udp.Payload

		report.TotalPackets++

		// Check if SIP (text-based)
		payloadStr := string(payload)
		if strings.HasPrefix(payloadStr, "INVITE ") || strings.HasPrefix(payloadStr, "SIP/2.0 ") ||
			strings.HasPrefix(payloadStr, "BYE ") || strings.HasPrefix(payloadStr, "OPTIONS ") ||
			strings.HasPrefix(payloadStr, "ACK ") || strings.HasPrefix(payloadStr, "CANCEL ") {

			report.SIPPackets++
			firstLine := strings.SplitN(payloadStr, "\r\n", 2)[0]
			method := strings.Split(firstLine, " ")[0]
			report.Packets = append(report.Packets, PacketDetail{
				Index:       pktIdx,
				TimeOffsetS: math.Round(offsetS*1000) / 1000,
				Timestamp:   pktTime,
				Protocol:    "SIP",
				SrcAddr:     fmt.Sprintf("%s:%d", srcAddr, udp.SrcPort),
				DstAddr:     fmt.Sprintf("%s:%d", dstAddr, udp.DstPort),
				Info:        fmt.Sprintf("SIP %s", method),
			})

			report.Timeline = append(report.Timeline, TimelineSpan{
				Type:   "SIP",
				StartS: offsetS,
				EndS:   offsetS + 0.1,
				Label:  method,
			})
			continue
		}

		// Check if RTP
		var rtpPkt rtp.Packet
		if err := rtpPkt.Unmarshal(payload); err == nil && rtpPkt.Version == 2 {
			report.RTPPackets++

			// Check sequence gap
			if hasSeq {
				expectedSeq := lastSeq + 1
				if rtpPkt.SequenceNumber > expectedSeq && (rtpPkt.SequenceNumber-expectedSeq) < 3000 {
					report.PacketsLost += uint64(rtpPkt.SequenceNumber - expectedSeq)
				}
			}
			lastSeq = rtpPkt.SequenceNumber
			hasSeq = true

			// Jitter calculation
			arrMs := float64(pktTime.UnixNano()) / 1e6
			tsMs := float64(rtpPkt.Timestamp) / 8.0
			transit := arrMs - tsMs
			if hasPreviousRx {
				d := math.Abs(transit - lastTransit)
				currentJitter = currentJitter + (d-currentJitter)/16.0
				if currentJitter > report.MaxJitterMs {
					report.MaxJitterMs = currentJitter
				}
				totalJitter += currentJitter
				jitterSamples++
			} else {
				hasPreviousRx = true
			}
			lastTransit = transit

			// ED-137 Header Extension
			pttStr := "OFF"
			squ := false
			sqiVal := uint8(0)
			infoStr := fmt.Sprintf("Len=%dB PT=%d", len(rtpPkt.Payload), rtpPkt.PayloadType)

			if rtpPkt.Extension && rtpPkt.ExtensionProfile == ed137.ProfileED137Radio {
				extData := rtpPkt.GetExtension(0)
				if ext, err := ed137.DecodePayload(extData); err == nil && ext != nil {
					if ext.PTTType != ed137.PTTOff {
						pttStr = fmt.Sprintf("%s (ID:%d)", ext.PTTType.String(), ext.PTTID)
					}
					squ = ext.Squelch
					sqiVal = ext.SQI
					if sqiVal > 0 {
						totalSQI += int(sqiVal)
						sqiCount++
					}

					if len(rtpPkt.Payload) == 0 && ext.PTTType == ed137.PTTOff && !squ {
						report.R2SPackets++
						infoStr = "R2S-KeepAlive"
					}

					// Timeline span tracking
					if ext.PTTType != ed137.PTTOff {
						if activePTTSpan == nil {
							activePTTSpan = &TimelineSpan{Type: "PTT", StartS: offsetS, Label: "PTT ON"}
						}
						activePTTSpan.EndS = offsetS + 0.05
					} else if activePTTSpan != nil {
						report.Timeline = append(report.Timeline, *activePTTSpan)
						activePTTSpan = nil
					}

					if squ {
						if activeSQUSpan == nil {
							activeSQUSpan = &TimelineSpan{Type: "SQU", StartS: offsetS, Label: "SQU ON"}
						}
						activeSQUSpan.EndS = offsetS + 0.05
					} else if activeSQUSpan != nil {
						report.Timeline = append(report.Timeline, *activeSQUSpan)
						activeSQUSpan = nil
					}
				}
			}

			// Audio decode
			if len(rtpPkt.Payload) > 0 {
				switch rtpPkt.PayloadType {
				case codec.PayloadTypePCMA:
					report.CodecName = "PCMA (G.711 A-law)"
					samples := codec.DecodeALaw(rtpPkt.Payload)
					pcmSamples = append(pcmSamples, samples...)
				case codec.PayloadTypePCMU:
					report.CodecName = "PCMU (G.711 μ-law)"
					samples := codec.DecodeULaw(rtpPkt.Payload)
					pcmSamples = append(pcmSamples, samples...)
				}
			}

			report.Packets = append(report.Packets, PacketDetail{
				Index:       pktIdx,
				TimeOffsetS: math.Round(offsetS*1000) / 1000,
				Timestamp:   pktTime,
				Protocol:    "RTP",
				SrcAddr:     fmt.Sprintf("%s:%d", srcAddr, udp.SrcPort),
				DstAddr:     fmt.Sprintf("%s:%d", dstAddr, udp.DstPort),
				Seq:         rtpPkt.SequenceNumber,
				SSRC:        rtpPkt.SSRC,
				PTT:         pttStr,
				Squelch:     squ,
				SQI:         sqiVal,
				JitterMs:    math.Round(currentJitter*100) / 100,
				Info:        infoStr,
			})
		}
	}

	if activePTTSpan != nil {
		report.Timeline = append(report.Timeline, *activePTTSpan)
	}
	if activeSQUSpan != nil {
		report.Timeline = append(report.Timeline, *activeSQUSpan)
	}

	// Final calculations
	duration := lastPktTime.Sub(firstPktTime).Seconds()
	if duration < 0 {
		duration = 0
	}
	report.DurationS = duration
	report.DurationStr = fmt.Sprintf("%02d:%02d", int(duration)/60, int(duration)%60)

	if jitterSamples > 0 {
		report.AvgJitterMs = math.Round((totalJitter/float64(jitterSamples))*100) / 100
	}
	report.MaxJitterMs = math.Round(report.MaxJitterMs*100) / 100

	//nolint:gosec // G115: non-negative packet count
	totalReceived := uint64(report.RTPPackets)
	if totalReceived+report.PacketsLost > 0 {
		report.LossRatePct = math.Round(float64(report.PacketsLost)/float64(totalReceived+report.PacketsLost)*1000) / 10
	}

	if sqiCount > 0 {
		report.AvgSQI = math.Round(float64(totalSQI) / float64(sqiCount))
	} else {
		report.AvgSQI = 100
	}

	// Rebuild WAV
	if len(pcmSamples) > 0 {
		report.RestoredWAVData = media.EncodeWAV(pcmSamples, 8000)
	}

	return report, nil
}

// BuildPCAPFromPackets writes an in-memory raw PCAP file from Ethernet frames.
func BuildPCAPFromPackets(packets [][]byte, timestamps []time.Time) ([]byte, error) {
	var buf bytes.Buffer
	writer := pcapgo.NewWriter(&buf)
	if err := writer.WriteFileHeader(65535, layers.LinkTypeEthernet); err != nil {
		return nil, err
	}

	for i, rawPkt := range packets {
		t := time.Now()
		if i < len(timestamps) {
			t = timestamps[i]
		}
		ci := gopacket.CaptureInfo{
			Timestamp:     t,
			CaptureLength: len(rawPkt),
			Length:        len(rawPkt),
		}
		if err := writer.WritePacket(ci, rawPkt); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// EncapsulateUDPFrame wraps a raw UDP payload in Ethernet + IPv4 + UDP headers suitable for PCAP export.
func EncapsulateUDPFrame(srcIPStr string, srcPort uint16, dstIPStr string, dstPort uint16, payload []byte) ([]byte, error) {
	srcIP := net.ParseIP(srcIPStr)
	if srcIP == nil || srcIP.To4() == nil {
		srcIP = net.IPv4(127, 0, 0, 1)
	}
	dstIP := net.ParseIP(dstIPStr)
	if dstIP == nil || dstIP.To4() == nil {
		dstIP = net.IPv4(127, 0, 0, 1)
	}

	eth := &layers.Ethernet{
		SrcMAC:       net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01},
		DstMAC:       net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x02},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version:  4,
		TTL:      64,
		Protocol: layers.IPProtocolUDP,
		SrcIP:    srcIP.To4(),
		DstIP:    dstIP.To4(),
	}
	udp := &layers.UDP{
		SrcPort: layers.UDPPort(srcPort),
		DstPort: layers.UDPPort(dstPort),
	}
	if err := udp.SetNetworkLayerForChecksum(ip); err != nil {
		return nil, err
	}

	buf := gopacket.NewSerializeBuffer()
	opts := gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}
	if err := gopacket.SerializeLayers(buf, opts, eth, ip, udp, gopacket.Payload(payload)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
