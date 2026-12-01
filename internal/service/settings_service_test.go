package service

import "testing"

func TestValidateICPNumber(t *testing.T) {
	valid := []string{"", "京ICP备12345678号", "京ICP备12345678号-1", "粤ICP备2024012345号-2"}
	for _, value := range valid {
		if _, err := validateICPNumber(value); err != nil {
			t.Errorf("validateICPNumber(%q) error = %v, want nil", value, err)
		}
	}
	invalid := []string{"ICP备12345678号", "京ICP12345678号", "京ICP备abc号", "京ICP备12345678"}
	for _, value := range invalid {
		if _, err := validateICPNumber(value); err == nil {
			t.Errorf("validateICPNumber(%q) error = nil, want error", value)
		}
	}
}

func TestValidatePoliceNumberAndCode(t *testing.T) {
	if _, err := validatePoliceNumber(""); err != nil {
		t.Fatalf("empty police number should be allowed: %v", err)
	}
	if _, err := validatePoliceNumber("京公网安备11010502030143号"); err != nil {
		t.Fatalf("valid police number rejected: %v", err)
	}
	if _, err := validatePoliceNumber("公网安备123号"); err == nil {
		t.Fatal("invalid police number accepted")
	}
	settings := Settings{PoliceNumber: "京公网安备11010502030143号"}
	if got := settings.PoliceCode(); got != "11010502030143" {
		t.Fatalf("PoliceCode() = %q, want 11010502030143", got)
	}
	if got := (Settings{}).PoliceCode(); got != "" {
		t.Fatalf("PoliceCode() on empty = %q, want empty", got)
	}
}
