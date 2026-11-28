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

package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/sh0jitmy/aerovoice/internal/config"
	"github.com/sh0jitmy/aerovoice/internal/grs"
	"github.com/sh0jitmy/aerovoice/internal/version"
)

type runningStation struct {
	svc *grs.Service
	web *grs.WebServer
}

func main() {
	configPath := flag.String("config", "configs/grs.yaml", "Path to GRS configuration YAML (single or multi-station)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("Aerovoice GRS Emulator Version %s (Commit: %s, Built: %s)\n",
			version.Version, version.Commit, version.Date)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	slog.Info("Starting Aerovoice GRS Emulator (ED-137C Radio Testbench)", "version", version.Version)

	cfg, err := config.LoadGRSConfig(*configPath)
	if err != nil {
		slog.Error("Failed to load GRS configuration", "path", *configPath, "error", err)
		os.Exit(1)
	}

	stations := cfg.StationConfigs()
	running := make([]runningStation, 0, len(stations))
	defer func() {
		for _, rs := range running {
			_ = rs.web.Close()
			_ = rs.svc.Close()
		}
	}()

	for _, st := range stations {
		stCfg := &config.GRSConfig{
			GRS:      st,
			Security: cfg.Security,
		}
		svc, err := grs.NewService(stCfg)
		if err != nil {
			slog.Error("Failed to initialize GRS service", "station", st.StationName, "error", err)
			os.Exit(1)
		}

		webSvr, err := grs.NewWebServer(svc, st.WebHost, st.WebPort)
		if err != nil {
			_ = svc.Close()
			slog.Error("Failed to start GRS Web Console", "station", st.StationName, "error", err)
			os.Exit(1)
		}

		if err := webSvr.Start(); err != nil {
			_ = webSvr.Close()
			_ = svc.Close()
			slog.Error("Failed to launch GRS Web server", "station", st.StationName, "error", err)
			os.Exit(1)
		}

		running = append(running, runningStation{svc: svc, web: webSvr})
		slog.Info("GRS Emulator operational",
			"station", st.StationName,
			"frequency", st.Frequency,
			"web_url", fmt.Sprintf("http://%s:%d", st.WebHost, st.WebPort),
			"sip_port", st.SIPPort,
			"rtp_port", st.RTPPort,
		)
	}

	// Wait for OS shutdown signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	slog.Info("Shutting down Aerovoice GRS Emulator...")
}
