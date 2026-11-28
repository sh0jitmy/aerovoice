# Aerovoice - EUROCAE ED-137C Radio & Telephony Verification Suite

[![CI](https://github.com/sh0jitmy/aerovoice/actions/workflows/ci.yml/badge.svg)](https://github.com/sh0jitmy/aerovoice/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat&logo=go)](https://golang.org)
[![EUROCAE ED-137C](https://img.shields.io/badge/EUROCAE-ED--137C-0284c7)](https://www.eurocae.net)
[![GitHub Pages](https://img.shields.io/badge/GitHub_Pages-E2E_Reports-brightgreen?logo=github)](https://sh0jitmy.github.io/aerovoice/)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

[English](README.md) | [日本語](README.ja.md)

> [!NOTE]
> **Purpose and Scope of This Software**:
> Aerovoice is an open-source prototype implementation designed for learning, verification, and interoperability testing of the European aviation VoIP standard **EUROCAE ED-137C** (specifically Volume 1 Radio, Volume 2 Telephone, Volume 4 Recording, and Volume 5 Supervision).
> It is not a commercially certified or type-approved avionics product and does not contain copyrighted normative figures or text from the EUROCAE specification documents.

---

## ✈️ Overview

Aerovoice is an enterprise-grade Air Traffic Management (ATM) voice communication testbench providing both a controller Voice Communication System (**VCS**) console and a Ground Radio Station (**GRS**) emulator in **100% Pure Go (`CGO_ENABLED=0`)**.
With zero CGO dependencies and zero external database requirements, it compiles and runs seamlessly across **macOS (Apple Silicon / Intel)** and **Windows (x86_64)**. It features full dual-language internationalization (English & Japanese) and realistic aviation phraseology audio.

By simply opening two browser tabs, operators and engineers can verify end-to-end aeronautical VoIP communication between the VCS console (`http://127.0.0.1:8082`) and the GRS testbench (`http://127.0.0.1:8081`):
- **Push-To-Talk (PTT)** transmission with ED-137 RTP header extensions
- **Downlink Squelch (SQU)** reception with 60 FPS real-time Web Audio FFT spectrum visualization
- **Direct Access (DA)** ground-to-ground telephony calls (1 kHz tone, 300 ms echo loopback, speech verification)
- **Dynamic Jitter Buffering** (10 ms – 120 ms slider control) and artificial network impairment injection (jitter & packet loss)
- **Audio Recording Catalog** with inline browser WAV playback and download (ED-137 Volume 4)
- **Live Node Supervision** with real-time SIP keepalive RTT latency monitoring (ED-137 Volume 5)
- **Offline PCAP Analyzer** for decoding ED-137 RTP headers and restoring audio waveforms

All E2E test results, visual screenshots, and verification metrics are automatically published to [GitHub Pages](https://sh0jitmy.github.io/aerovoice/) (available in both English and Japanese).

---

## 🚀 Key Features

### 1. Aeronautical Radio (EUROCAE ED-137C Volume 1)
- **ED-137C SIP/SDP Call Control & R2S Keepalive**: RFC 3261 / RFC 4566 / ED-137C compliant negotiation (`WG67-Version: radio.02`, `a=type:Radio`, `a=bss:RSSI`, `a=txrxmode`, `a=R2S-KeepAlivePeriod`, `a=R2S-KeepAliveMultiplier`, `a=fid`, optional SIPS/TLS & SRTP `RTP/SAVP`) with idle R2S keepalive packets.
- **ED-137 RTP Header Extensions & TLV Features**: Profile `0x0167` encoding and decoding for PTT Type (Normal / Priority / Emergency / Test), PTT-ID, Downlink Squelch (SQU), Signal Quality Index (SQI 0–100), SCT/PTT-Mute flags, and TLV Additional Features (BSS, CLIMAX, SELCAL).
- **PTT Priority Arbitration, Stuck-Mic Protection & Frequency Coupling**: GRS arbitrates competing controllers (`Emergency > Priority > Normal`), VCS supports multi-channel frequency coupling (simultaneous TX across coupled channels) and configurable Tx timeout (Stuck-Mic auto-release).
- **Main/Standby Auto-Failover & Best Signal Selection (BSS)**: Automatic or manual Main ↔ Standby GRS failover tied to Supervision/R2S health, plus highest-SQI BSS receiver selection and multi-station GRS launcher (`configs/grs-multi.yaml`).
- **Web Audio API & 60 FPS Canvas FFT**: Real-time 8 kHz sampling in the browser rendering an audio spectrum (0–4 kHz) and responsive VU meter with 100% offline embedded `htmx.min.js` (`//go:embed`).
- **Acoustic Silence Control (Audio ON / OFF)**: Fully suspends the Web Audio `AudioContext` and microphone media stream when Audio is OFF, eliminating background speaker hiss and microphone loopback.
- **Active Dynamic Jitter Buffer Playout**: Time-paced `JitterBuffer` reordering and playout pipeline with talkspurt re-anchoring, real-time 10 ms – 120 ms slider depth tuning, and late-packet drop telemetry.

### 2. Ground-to-Ground Telephony (EUROCAE ED-137C Volume 2)
- **Direct Access (DA) Bidirectional Calling**: One-click full-duplex intercom calls plus incoming call (`180 Ringing`) handling on VCS with Answer / Reject controls (or configurable auto-answer).
- **Multi-Language Speech Test Calls**: Automated English ATC speech ("This is an ED-137 telephone quality test...") and Japanese speech playback for clear voice intelligibility assessment.
- **1 kHz Pure Tone & 300 ms Echo Loopback Calls**: Line continuity, acoustic distortion validation, and 300 ms loopback self-monitoring.

### 3. Legal Recording & SIPREC (EUROCAE ED-137C Volume 4)
- **Automated WAV + JSON Sidecar Catalog**: Captures PTT transmissions, SQU downlinks, and telephony calls into 8 kHz 16-bit PCM WAV files paired with ED-137 Vol.4 JSON metadata sidecars (frequency, peers, PTT/SQU event timeline, SQI, loss rate).
- **SIPREC (RFC 7866) Client**: Optional Session Recording Client (SRC) transmitting `multipart/mixed` (`application/sdp` + `application/rs-metadata+xml`) INVITEs to a configured SRS (`recording.siprec_srs_uri`).

### 4. Station Supervision, Observability & Security (ED-137C Volume 5)
- **SIP OPTIONS Keepalive & Auto-Failover**: Background SIP OPTIONS health checks with RTT tracking and automatic Main → Standby channel failover.
- **Prometheus `/metrics` & Go 1.27 `goroutineleak` Diagnostics**: Zero-dependency `/metrics` endpoint on VCS & GRS plus opt-in loopback-only `/debug/pprof/goroutineleak`.
- **Hardened Network Security**: Configurable Bearer Token / Basic Auth middleware, WebSocket `CheckOrigin` validation, recording path traversal protection, and SIPS (TLS) / SRTP configuration.

### 5. Post-Incident PCAP / PCAPNG Analyzer & Live Capture
- **In-Browser Wireshark Alternative**: Drag and drop `.pcap` or `.pcapng` files (supporting Ethernet, macOS BSD Loopback `lo0`, Linux SLL, IPv4/IPv6) or record directly from VCS with one-click **Live Capture** to decode SIP/ED-137 RTP/R2S headers and restore WAV waveforms.

### 6. Headless ED-137C Conformance CLI (`bin/aerovoice-check`)
- **Automated Interoperability Suite**: Run `bin/aerovoice-check -target sip:radio@127.0.0.1:5070 -junit report.xml -json report.json` in CI/CD or vendor acceptance testing to verify OPTIONS, INVITE/SDP, PTT TX, R2S Keepalive, and BYE teardown without a browser.

---

## 🏗️ System Architecture

```mermaid
graph TD
    subgraph "VCS Host (Controller Position :8082)"
        Browser["Controller Browser<br/>(HTMX Web Console)"]
        VCS_Web["VCS Web Engine<br/>(internal/vcs)"]
        VCS_FSM["Radio & Call FSM<br/>(internal/channel)"]
        VCS_Media["Audio Engine & Jitter Buffer<br/>(internal/media)"]
        VCS_SIP["SIP User Agent (:5060)<br/>(internal/sip)"]
        VCS_Recorder["Audio Catalog & WAV Storage<br/>(internal/media)"]
    end

    subgraph "GRS Host (Ground Radio Station :8081)"
        GRS_Web["GRS Web Testbench<br/>(internal/grs)"]
        GRS_SIP["SIP Radio UAS (:5070)<br/>(internal/sip)"]
        GRS_Media["RTP Loopback & Generator<br/>(internal/media)"]
        GRS_Impair["Network Impairment Injector<br/>(Jitter / Loss / Silent Drop)"]
    end

    Browser <-->|"HTTP / HTMX & Web Audio"| VCS_Web
    VCS_Web <--> VCS_FSM
    VCS_FSM <--> VCS_Media
    VCS_FSM <--> VCS_SIP
    VCS_Media <--> VCS_Recorder

    VCS_SIP <-->|"ED-137 SIP (RFC 3261 / RFC 4566)"| GRS_SIP
    VCS_Media <-->|"ED-137 RTP (PTT/SQU/SQI 0x0167)"| GRS_Impair
    GRS_Impair <--> GRS_Media
    GRS_Web <--> GRS_SIP
    GRS_Web <--> GRS_Media
```

### Inter-System Protocols & Port Reference

Port numbers and binding interfaces can be customized via YAML configuration files (`configs/vcs.yaml`, `configs/grs.yaml`) or environment variables (`AEROVOICE_*`):

| Protocol | Default VCS Port | Default GRS Port | Config Key (`configs/*.yaml`) | Purpose & Standard |
| :--- | :--- | :--- | :--- | :--- |
| **SIP** | `5060/udp` | `5070/udp` | `sip_port` | RFC 3261 / ED-137C Vol 1&2 (Call session INVITE/200 OK/BYE, OPTIONS keepalive) |
| **RTP** | `10000~/udp` | `20000~/udp` | `rtp_port_start`, `rtp_host` | RFC 3550 / ED-137C Vol 1 (G.711 A-law/μ-law + Header Extension `0x0167` for PTT/SQU) |
| **HTTP/WS** | `8082/tcp` | `8081/tcp` | `http_port` | Controller Console / Radio Testbench UI, Real-time WebSocket audio streaming |
| **Audio Recorder** | Default 100 rec / 5 min | - | `recording.max_recordings`, `recording.max_duration_seconds` | ED-137 Vol 4 Legal recording storage (FIFO retention, ~480MB max budget) |

---

## ⚡ 5-Minute Interactive Quickstart

Experience a realistic two-screen aeronautical communication session using your local browser:

### Step 1: Launch VCS and GRS Services

Open two terminal windows:

```bash
# Terminal 1: Start GRS Ground Radio Station Emulator (port 8081)
make grs-run

# Terminal 2: Start VCS Controller Console (port 8082)
make vcs-run
```

*(Alternatively, run `make demo` to automatically start both services).*

### Step 2: Open Dual Browser Consoles

Arrange two browser windows side by side:
- **Left Window (VCS Console)**: [http://127.0.0.1:8082](http://127.0.0.1:8082)
- **Right Window (GRS Testbench)**: [http://127.0.0.1:8081](http://127.0.0.1:8081)

Click the **"🔊 Enable Audio"** button in the top-right corner of the VCS console to activate browser audio synthesis.

### Step 3: Test Push-To-Talk (PTT) Transmission
1. In the VCS console under **TWR Main (118.100 MHz)**, click **"Connect to GRS"**.
2. Click **"PUSH TO TALK"** (or hold **Spacebar**), or click **"🗣️ Send ATC Voice (Speech TX)"**.
3. Observe the green PTT lamp turn active on VCS, while the GRS VU meter deflects and audio plays through your speakers.

### Step 4: Test Squelch (SQU) Reception & 60 FPS FFT Spectrum
1. In the GRS console (right window), toggle **"Squelch Downlink"** to **ON**.
2. In the VCS console (left window), observe the **SQU lamp illuminate**.
3. Watch the **Canvas FFT Spectrum Analyzer** render the live audio spectrum and formants at 60 FPS.

### Step 5: Test Ground-to-Ground Telephony (Direct Access)
1. In the VCS console, switch to the **"Telephony (DA)"** tab.
2. Click **"Human Speech Test Call"** or **"1kHz Tone Test Call"**.
3. An ED-137 full-duplex telephone call is established immediately, streaming voice prompts and updating jitter measurements in real time.

---

## ⚙️ Configuration

Aerovoice configuration is centrally managed via YAML files in `configs/`:

### VCS Configuration (`configs/vcs.yaml`)
```yaml
vcs:
  sip_host: "127.0.0.1"
  sip_port: 5060
  rtp_host: "127.0.0.1"
  rtp_port_start: 10000
  web_host: "127.0.0.1"
  web_port: 8082
  default_ptime: 10
  default_jitter_buffer_ms: 40

channels:
  - id: "ch-twr"
    name: "TWR Main"
    frequency: "118.100 MHz"
    grs_sip_uri: "sip:radio@127.0.0.1:5070"
    role: "Main"
    ptime: 10
    jitter_buffer_ms: 40

telephony:
  direct_access:
    - id: "da-twr"
      name: "TWR Tower"
      target_sip_uri: "sip:101@127.0.0.1:5070"
    - id: "da-speech-test"
      name: "Speech Test Call"
      target_sip_uri: "sip:speech-test@127.0.0.1:5070"
```

### GRS Configuration (`configs/grs.yaml`)
```yaml
grs:
  station_name: "Tokyo-GRS-01"
  frequency: "118.100 MHz"
  sip_host: "127.0.0.1"
  sip_port: 5070
  rtp_host: "127.0.0.1"
  rtp_port: 20000
  web_host: "127.0.0.1"
  web_port: 8081
  default_ptime: 10
  loopback_echo: true
  audio_source: "pilot_voice" # Options: pilot_voice (EN), pilot_voice_ja (JA), tone_1khz, beep_400hz, loopback
  telephone:
    auto_answer: true
    auto_answer_mode: "speech"
```

---

## 🛠️ Build & Development Commands

```bash
# Build applications
make build            # Build bin/vcs and bin/grs-emulator
make build-windows    # Cross-compile Windows (x86_64) binaries in bin/dist/
make build-cross      # Cross-compile for Windows and macOS

# Running services
make vcs-run          # Launch VCS console on http://127.0.0.1:8082
make grs-run          # Launch GRS emulator on http://127.0.0.1:8081
make demo             # Launch automated interactive 2-screen demo

# Code quality & static analysis
make fmt              # Format Go source code
make lint             # Run golangci-lint (0-issue enforcement)
make license-check    # Verify Apache-2.0 and author license headers

# Multi-Tier E2E Testing
make test             # Run unit tests with -race and coverage verification (>= 80%)
make aerovoice-test   # Run ED-137 protocol verification test suite
make vcs-frontend-e2e # Run Headless Chrome E2E test suite & generate visual HTML reports
```

---

## 🔬 Multi-Tier E2E Testing & GitHub Pages

Aerovoice enforces a strict multi-tier verification framework:

| Test Tier | Command | Scope & Verification |
| :--- | :--- | :--- |
| **Layer 1: Unit & Protocol Tests** | `make test` | Parallel unit tests with `goleak` goroutine leak detection and >=80% core statement coverage check. |
| **Layer 2: Protocol Integration** | `make aerovoice-test` | End-to-end SIP/SDP negotiation, RTP G.711 codec roundtrip, and ED-137 `0x0167` header validation. |
| **Layer 3: Visual Frontend E2E** | `make vcs-frontend-e2e` | Automated Headless Chrome testing verifying all HTMX tabs, Web Audio API, and generating bilingual visual HTML reports. |

### Live GitHub Pages Reports
Visual E2E test reports, test assertion matrices, and headless Chrome multi-tab snapshots are published on GitHub Pages:
- **Landing Portal**: [https://sh0jitmy.github.io/aerovoice/](https://sh0jitmy.github.io/aerovoice/)
- **English Visual E2E Report**: [https://sh0jitmy.github.io/aerovoice/en/](https://sh0jitmy.github.io/aerovoice/en/)
- **Japanese Visual E2E Report**: [https://sh0jitmy.github.io/aerovoice/ja/](https://sh0jitmy.github.io/aerovoice/ja/)

---

## 📜 Compliance & Standards

Aerovoice implements key profiles defined in the following international standards:
- **EUROCAE ED-137C Volume 1**: Interoperability Standards for VoIP ATM Systems (Radio).
- **EUROCAE ED-137C Volume 2**: Interoperability Standards for VoIP ATM Systems (Telephone).
- **EUROCAE ED-137C Volume 4**: Recording Interfaces for VoIP ATM Systems.
- **EUROCAE ED-137C Volume 5**: Supervision and Monitoring for VoIP ATM Systems.
- **IETF RFC 3261**: SIP: Session Initiation Protocol.
- **IETF RFC 4566**: SDP: Session Description Protocol.
- **IETF RFC 3550**: RTP: A Transport Protocol for Real-Time Applications.

---

## 📄 License

This project is licensed under the **Apache License 2.0**. See the [LICENSE](LICENSE) file for details.
