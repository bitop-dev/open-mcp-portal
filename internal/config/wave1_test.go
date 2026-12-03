package config

import (
	"os"
	"testing"
)

func TestAuditMinRetentionDaysSetTracking(t *testing.T) {
	t.Setenv("AUDIT_MIN_RETENTION_DAYS", "")
	if err := os.Unsetenv("AUDIT_MIN_RETENTION_DAYS"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuditMinRetentionDaysSet {
		t.Fatal("expected AuditMinRetentionDaysSet=false when env var is unset")
	}
	t.Setenv("AUDIT_MIN_RETENTION_DAYS", "90")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AuditMinRetentionDaysSet || cfg.AuditMinRetentionDays != 90 {
		t.Fatalf("got set=%v days=%d, want true/90", cfg.AuditMinRetentionDaysSet, cfg.AuditMinRetentionDays)
	}
}
