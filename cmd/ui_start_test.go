package cmd

import "testing"

func TestUIOpensIncidentWorkspace(t *testing.T) {
	if f := uiCmd.Flags().Lookup("tab"); f == nil || f.DefValue != "incident" {
		t.Fatal("datadog ui must start in Incident, including --demo")
	}
	if f := uiCmd.Flags().Lookup("lang"); f == nil {
		t.Fatal("missing language override")
	}
}
