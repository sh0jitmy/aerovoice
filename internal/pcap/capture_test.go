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
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcapgo"
	"github.com/pion/rtp/v2"
	"github.com/sh0jitmy/aerovoice/internal/ed137"
	"github.com/sh0jitmy/aerovoice/internal/media/codec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildTestRTPBytes(t *testing.T, seq uint16, ts uint32, ptt ed137.PTTType, squ bool, sqi uint8, payload []byte) []byte {
	t.Helper()
	ext := &ed137.RadioHeaderExtension{
		PTTType: ptt,
		Squelch: squ,
		PTTID:   1,
		SQI:     sqi,
	}
	pkt := &rtp.Packet{
		Header: rtp.Header{
			Version:          2,
			PayloadType:      codec.PayloadTypePCMA,
			SequenceNumber:   seq,
			Timestamp:        ts,
			SSRC:             0x12345678,
			Extension:        true,
			ExtensionProfile: ed137.ProfileED137Radio,
		},
		Payload: payload,
	}
	require.NoError(t, pkt.SetExtension(0, ext.EncodePayload()))
	b, err := pkt.Marshal()
	require.NoError(t, err)
	return b
}

func TestAnalyzePCAP_PCAPNGAndR2SKeepalive(t *testing.T) {
	t.Parallel()

	var ngBuf bytes.Buffer
	ngWriter, err := pcapgo.NewNgWriter(&ngBuf, layers.LinkTypeEthernet)
	require.NoError(t, err)

	r2sPayload := buildTestRTPBytes(t, 1, 0, ed137.PTTOff, false, 95, nil)
	audioPayload := buildTestRTPBytes(t, 2, 80, ed137.PTTNormal, true, 90, make([]byte, 80))

	f1, err := EncapsulateUDPFrame("127.0.0.1", 10000, "127.0.0.1", 20000, r2sPayload)
	require.NoError(t, err)
	f2, err := EncapsulateUDPFrame("127.0.0.1", 10000, "127.0.0.1", 20000, audioPayload)
	require.NoError(t, err)

	now := time.Now()
	require.NoError(t, ngWriter.WritePacket(gopacket.CaptureInfo{Timestamp: now, CaptureLength: len(f1), Length: len(f1)}, f1))
	require.NoError(t, ngWriter.WritePacket(gopacket.CaptureInfo{Timestamp: now.Add(20 * time.Millisecond), CaptureLength: len(f2), Length: len(f2)}, f2))
	require.NoError(t, ngWriter.Flush())

	report, err := AnalyzePCAP(bytes.NewReader(ngBuf.Bytes()), "capture.pcapng")
	require.NoError(t, err)
	assert.Equal(t, "pcapng", report.Format)
	assert.Equal(t, 2, report.RTPPackets)
	assert.Equal(t, 1, report.R2SPackets)
	assert.NotEmpty(t, report.RestoredWAVData)
}

func TestAnalyzePCAP_LoopbackLinkType(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	writer := pcapgo.NewWriter(&buf)
	require.NoError(t, writer.WriteFileHeader(65535, layers.LinkTypeNull))

	sipMsg := []byte("OPTIONS sip:radio@127.0.0.1:5070 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5060\r\n\r\n")
	ip := &layers.IPv4{
		Version:  4,
		TTL:      64,
		Protocol: layers.IPProtocolUDP,
		SrcIP:    net.IPv4(127, 0, 0, 1).To4(),
		DstIP:    net.IPv4(127, 0, 0, 1).To4(),
	}
	udp := &layers.UDP{SrcPort: 5060, DstPort: 5070}
	require.NoError(t, udp.SetNetworkLayerForChecksum(ip))

	sb := gopacket.NewSerializeBuffer()
	require.NoError(t, gopacket.SerializeLayers(sb, gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}, ip, udp, gopacket.Payload(sipMsg)))

	// BSD Null/Loopback 4-byte AF_INET header (little endian = 2)
	loopHdr := make([]byte, 4)
	binary.LittleEndian.PutUint32(loopHdr, 2)
	frame := append(loopHdr, sb.Bytes()...)

	require.NoError(t, writer.WritePacket(gopacket.CaptureInfo{Timestamp: time.Now(), CaptureLength: len(frame), Length: len(frame)}, frame))

	report, err := AnalyzePCAP(bytes.NewReader(buf.Bytes()), "lo0.pcap")
	require.NoError(t, err)
	assert.Equal(t, "pcap", report.Format)
	assert.Equal(t, 1, report.SIPPackets)
}

func TestLiveCapture_RecordAndAnalyze(t *testing.T) {
	t.Parallel()

	capBuf := NewLiveCapture(10)
	assert.False(t, capBuf.IsActive())

	capBuf.Start()
	assert.True(t, capBuf.IsActive())

	sipPayload := []byte("INVITE sip:radio@127.0.0.1:5070 SIP/2.0\r\n\r\n")
	rtpPayload := buildTestRTPBytes(t, 10, 800, ed137.PTTNormal, false, 98, make([]byte, 80))

	capBuf.RecordUDP("127.0.0.1", 5060, "127.0.0.1", 5070, sipPayload)
	capBuf.RecordUDP("127.0.0.1", 10000, "127.0.0.1", 20000, rtpPayload)
	capBuf.Stop()

	st := capBuf.Status()
	assert.False(t, st.Active)
	assert.Equal(t, 2, st.PacketCount)

	pcapBytes, err := capBuf.ExportPCAP()
	require.NoError(t, err)

	report, err := AnalyzePCAP(bytes.NewReader(pcapBytes), "live.pcap")
	require.NoError(t, err)
	assert.Equal(t, 1, report.SIPPackets)
	assert.Equal(t, 1, report.RTPPackets)
	assert.NotEmpty(t, report.RestoredWAVData)
}
