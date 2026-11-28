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

package metrics

import (
	"fmt"
	"io"
	"runtime"
	"strings"
)

// VCSChannelMetric summarizes per-channel telemetry for Prometheus exposition.
type VCSChannelMetric struct {
	ID                string
	Name              string
	Frequency         string
	ActiveRole        string
	Connected         bool
	PTTActive         bool
	SQUActive         bool
	BSSSelected       bool
	SQI               uint8
	RxJitterMs        float64
	LossRatePct       float64
	RxPackets         uint64
	TxPackets         uint64
	JitterDroppedLate uint64
	FailoverCount     uint64
}

// SupervisionMetric summarizes SIP OPTIONS supervision health for a node.
type SupervisionMetric struct {
	TargetURI  string
	Online     bool
	RTTMs      float64
	CheckCount uint64
	FailCount  uint64
}

// VCSSnapshot holds all metrics exported by a VCS instance.
type VCSSnapshot struct {
	Channels        []VCSChannelMetric
	Supervision     []SupervisionMetric
	TelephonyActive bool
	RecordingsCount int
	LiveCapturePkts int
}

// GRSSnapshot holds all metrics exported by a GRS emulator instance.
type GRSSnapshot struct {
	StationName       string
	Frequency         string
	SessionConnected  bool
	RxPTTActive       bool
	TxSQUActive       bool
	RxJitterMs        float64
	LossRatePct       float64
	PacketsReceived   uint64
	PacketsSent       uint64
	JitterDroppedLate uint64
	PTTBlockedCount   uint64
	PTTOverrideCount  uint64
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return v
}

func boolFloat(b bool) int {
	if b {
		return 1
	}
	return 0
}

// WriteRuntimeMetrics writes shared Go runtime metrics in Prometheus text exposition format.
func WriteRuntimeMetrics(w io.Writer) {
	_, _ = fmt.Fprintf(w, "# HELP aerovoice_go_goroutines Number of live goroutines.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_go_goroutines gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_go_goroutines %d\n", runtime.NumGoroutine())
	_, _ = fmt.Fprintf(w, "# HELP aerovoice_go_version_info Go runtime version metadata.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_go_version_info gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_go_version_info{version=\"%s\"} 1\n", escapeLabel(runtime.Version()))
}

// WriteVCSMetrics writes Prometheus 0.0.4 metrics for the VCS console.
func WriteVCSMetrics(w io.Writer, snap VCSSnapshot) {
	WriteRuntimeMetrics(w)

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_channels_total Total configured radio channels.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_channels_total gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_vcs_channels_total %d\n", len(snap.Channels))

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_telephony_active Whether a VCS telephony call is active (1=yes, 0=no).\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_telephony_active gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_vcs_telephony_active %d\n", boolFloat(snap.TelephonyActive))

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_recordings_total Total WAV recordings stored in catalog.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_recordings_total gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_vcs_recordings_total %d\n", snap.RecordingsCount)

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_live_capture_packets Packets currently buffered in live PCAP capture.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_live_capture_packets gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_vcs_live_capture_packets %d\n", snap.LiveCapturePkts)

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_channel_rx_jitter_ms Current RTP receive jitter in milliseconds.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_channel_rx_jitter_ms gauge\n")
	for _, ch := range snap.Channels {
		lbl := fmt.Sprintf(`channel="%s",frequency="%s",role="%s"`, escapeLabel(ch.ID), escapeLabel(ch.Frequency), escapeLabel(ch.ActiveRole))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_connected{%s} %d\n", lbl, boolFloat(ch.Connected))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_ptt_active{%s} %d\n", lbl, boolFloat(ch.PTTActive))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_squ_active{%s} %d\n", lbl, boolFloat(ch.SQUActive))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_bss_selected{%s} %d\n", lbl, boolFloat(ch.BSSSelected))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_sqi{%s} %d\n", lbl, ch.SQI)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_rx_jitter_ms{%s} %.3f\n", lbl, ch.RxJitterMs)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_loss_rate_pct{%s} %.3f\n", lbl, ch.LossRatePct)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_rx_packets_total{%s} %d\n", lbl, ch.RxPackets)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_tx_packets_total{%s} %d\n", lbl, ch.TxPackets)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_jitter_dropped_late_total{%s} %d\n", lbl, ch.JitterDroppedLate)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_channel_failovers_total{%s} %d\n", lbl, ch.FailoverCount)
	}

	_, _ = fmt.Fprintf(w, "# HELP aerovoice_vcs_supervision_online Node supervision status (1=online, 0=offline).\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_vcs_supervision_online gauge\n")
	for _, sup := range snap.Supervision {
		lbl := fmt.Sprintf(`target="%s"`, escapeLabel(sup.TargetURI))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_supervision_online{%s} %d\n", lbl, boolFloat(sup.Online))
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_supervision_rtt_ms{%s} %.3f\n", lbl, sup.RTTMs)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_supervision_checks_total{%s} %d\n", lbl, sup.CheckCount)
		_, _ = fmt.Fprintf(w, "aerovoice_vcs_supervision_fails_total{%s} %d\n", lbl, sup.FailCount)
	}
}

// WriteGRSMetrics writes Prometheus 0.0.4 metrics for a GRS emulator instance.
func WriteGRSMetrics(w io.Writer, snap GRSSnapshot) {
	WriteRuntimeMetrics(w)

	lbl := fmt.Sprintf(`station="%s",frequency="%s"`, escapeLabel(snap.StationName), escapeLabel(snap.Frequency))
	_, _ = fmt.Fprintf(w, "# HELP aerovoice_grs_session_connected Whether a VCS SIP session is connected.\n")
	_, _ = fmt.Fprintf(w, "# TYPE aerovoice_grs_session_connected gauge\n")
	_, _ = fmt.Fprintf(w, "aerovoice_grs_session_connected{%s} %d\n", lbl, boolFloat(snap.SessionConnected))
	_, _ = fmt.Fprintf(w, "aerovoice_grs_rx_ptt_active{%s} %d\n", lbl, boolFloat(snap.RxPTTActive))
	_, _ = fmt.Fprintf(w, "aerovoice_grs_tx_squ_active{%s} %d\n", lbl, boolFloat(snap.TxSQUActive))
	_, _ = fmt.Fprintf(w, "aerovoice_grs_rx_jitter_ms{%s} %.3f\n", lbl, snap.RxJitterMs)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_loss_rate_pct{%s} %.3f\n", lbl, snap.LossRatePct)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_packets_received_total{%s} %d\n", lbl, snap.PacketsReceived)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_packets_sent_total{%s} %d\n", lbl, snap.PacketsSent)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_jitter_dropped_late_total{%s} %d\n", lbl, snap.JitterDroppedLate)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_ptt_blocked_total{%s} %d\n", lbl, snap.PTTBlockedCount)
	_, _ = fmt.Fprintf(w, "aerovoice_grs_ptt_override_total{%s} %d\n", lbl, snap.PTTOverrideCount)
}
