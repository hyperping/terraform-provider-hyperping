// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	hyperping "github.com/hyperping/hyperping-go"
)

// The CI script installs a dev override for the provider from this checkout.
func TestGeneratedConfigurationValidates(t *testing.T) {
	if os.Getenv("TF_VALIDATE_PROVIDER") != "1" {
		t.Skip("run scripts/validate-examples.sh to test the provider binary")
	}
	var hcl strings.Builder
	hcl.WriteString(`terraform {
 required_providers {
  hyperping = { source = "hyperping/hyperping" }
 }
}
`)
	g := &Generator{}
	script := "test(\"example\", async () => {})"
	period := 60
	start, end := "2030-01-01T00:00:00Z", "2030-01-01T01:00:00Z"
	g.generateMonitorHCL(&hcl, hyperping.Monitor{Name: "Browser", Protocol: "browser", Script: &script, CheckFrequency: 300, Regions: []string{"frankfurt"}})
	g.generateMonitorHCL(&hcl, hyperping.Monitor{Name: "API", Protocol: "http", URL: "https://example.com", RequestHeaders: []hyperping.RequestHeader{{Name: "Authorization", Value: "private-sample"}}})
	g.generateHealthcheckHCL(&hcl, hyperping.Healthcheck{Name: "Backup", PeriodValue: &period, PeriodType: "minutes", GracePeriod: 5})
	g.generateStatusPageHCL(&hcl, hyperping.StatusPage{Name: "Public", HostedSubdomain: "example.hyperping.app", Settings: hyperping.StatusPageSettings{Languages: []string{"fr"}}})
	g.generateMaintenanceHCL(&hcl, hyperping.Maintenance{Name: "Update", StartDate: &start, EndDate: &end, Monitors: []string{"mon_example"}})
	g.generateIncidentHCL(&hcl, hyperping.Incident{Title: hyperping.LocalizedText{En: "Outage"}})
	g.generateOutageHCL(&hcl, hyperping.Outage{UUID: "outage_1", Description: "Connectivity trouble"})
	g.generateOutageHCL(&hcl, hyperping.Outage{UUID: "outage_2", Description: "Connectivity trouble"})
	if strings.Contains(hcl.String(), "private-sample") {
		t.Fatal("header value leaked into generated configuration")
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "main.tf"), []byte(hcl.String()), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("terraform", "validate", "-no-color")
	cmd.Dir = work
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("validate: %v\n%s", err, output)
	}
}
