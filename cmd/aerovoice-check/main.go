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
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sh0jitmy/aerovoice/internal/conformance"
	"github.com/sh0jitmy/aerovoice/internal/version"
)

func main() {
	target := flag.String("target", "sip:radio@127.0.0.1:5070", "Target ED-137C GRS SIP URI")
	localHost := flag.String("local-host", "127.0.0.1", "Local bind IP address")
	ptime := flag.Int("ptime", 10, "RTP packetization time in ms (10 or 20)")
	timeoutSec := flag.Int("timeout", 5, "Per-step timeout in seconds")
	junitPath := flag.String("junit", "", "Optional output path for JUnit XML report")
	jsonPath := flag.String("json", "", "Optional output path for JSON report")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("Aerovoice ED-137C Conformance CLI Version %s (Commit: %s, Built: %s)\n",
			version.Version, version.Commit, version.Date)
		return
	}

	ctx := context.Background()
	report, err := conformance.RunSuite(ctx, conformance.Config{
		TargetURI: *target,
		LocalHost: *localHost,
		Ptime:     *ptime,
		Timeout:   time.Duration(*timeoutSec) * time.Second,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: Conformance suite failed to initialize: %v\n", err)
		os.Exit(2)
	}

	fmt.Printf("============================================================\n")
	fmt.Printf("Aerovoice EUROCAE ED-137C Conformance Report (%s)\n", report.TargetURI)
	fmt.Printf("============================================================\n")
	for _, tc := range report.Cases {
		status := "PASS"
		info := tc.Detail
		if !tc.Passed {
			status = "FAIL"
			info = tc.Error
		}
		fmt.Printf("[%s] %-26s (%.2fms) %s\n", status, tc.Name, tc.DurationMs, info)
	}
	fmt.Printf("------------------------------------------------------------\n")
	fmt.Printf("Summary: %d/%d passed, %d failed (%.2fms)\n", report.Passed, report.Total, report.Failed, report.DurationMs)

	if *junitPath != "" {
		clean := filepath.Clean(*junitPath)
		f, err := os.OpenFile(clean, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: failed to write JUnit report: %v\n", err)
			os.Exit(2)
		}
		_ = conformance.WriteJUnitXML(f, report)
		_ = f.Close()
		fmt.Printf("JUnit XML report written to %s\n", clean)
	}

	if *jsonPath != "" {
		clean := filepath.Clean(*jsonPath)
		f, err := os.OpenFile(clean, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: failed to write JSON report: %v\n", err)
			os.Exit(2)
		}
		_ = conformance.WriteJSON(f, report)
		_ = f.Close()
		fmt.Printf("JSON report written to %s\n", clean)
	}

	if report.Failed > 0 {
		os.Exit(1)
	}
}
