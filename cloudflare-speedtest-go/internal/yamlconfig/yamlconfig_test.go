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

	cfg = DefaultConfig()
	if cfg.Download.SpeedTestURLMode != SpeedTestURLModePreset || cfg.Download.PresetTestURL != PresetSpeedTestURL {
		t.Fatalf("unexpected speed test URL defaults: %+v", cfg.Download)
	}
	cfg.Download.SpeedTestURLMode = SpeedTestURLModeUpstream
	if err := cfg.Validate(); err != nil {
		t.Fatalf("upstream mode should validate, got: %v", err)
	}
	cfg.Download.SpeedTestURLMode = "invalid"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for invalid speed_test_url_mode")
	}
	cfg.Download.SpeedTestURLMode = SpeedTestURLModePreset
	cfg.Download.PresetTestURL = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for empty preset_test_url in preset mode")
	}
}
