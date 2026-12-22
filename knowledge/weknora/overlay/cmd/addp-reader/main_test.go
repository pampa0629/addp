package main

import (
	"os"
	"testing"
)

func TestPilotPDF(t *testing.T) {
	if os.Getenv("ADDP_SOURCE_SOCKET") == "" {
		t.Skip("requires isolated PDF source")
	}
	if run() != nil {
		t.Fatal("parse failed")
	}
}
