package yamlconfig

import "testing"

func TestDefaultConfigAndValidation(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Test.PingMethod != "icmp" {
		t.Fatalf("default PingMethod = %q, want icmp", cfg.Test.PingMethod)
	}
	if cfg.Test.InitialPingCount != 100 || cfg.Test.LongPingCandidates != 6 || cfg.Test.LongPingCount != 20 {
		t.Fatalf("unexpected ping defaults: %+v", cfg.Test)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should validate, got: %v", err)
	}

	cfg.Test.PingMethod = "tcp"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("tcp ping method should validate, got: %v", err)
	}

	cfg.Test.PingMethod = "invalid"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for invalid ping_method")
	}
}
