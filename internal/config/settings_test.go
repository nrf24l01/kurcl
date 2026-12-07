package config

import (
	"strings"
	"testing"
)

func TestSettingsCoverEveryFieldAndRoundTrip(t *testing.T) {
	cfg := Default()
	settings := Settings()
	if len(settings) < 30 {
		t.Fatalf("only %d settings; expected the full configuration", len(settings))
	}
	seen := map[string]bool{}
	groups := map[string]bool{}
	for _, group := range SettingGroups() {
		groups[group.Name] = true
	}
	for _, setting := range settings {
		if seen[setting.Key] {
			t.Fatalf("duplicate setting key %q", setting.Key)
		}
		seen[setting.Key] = true
		if !groups[setting.Group] {
			t.Fatalf("setting %q has unknown group %q", setting.Key, setting.Group)
		}
		value, err := cfg.SettingValue(setting.Key)
		if err != nil {
			t.Fatalf("SettingValue(%q) error = %v", setting.Key, err)
		}
		var copy Config = cfg
		if err := copy.ApplySetting(setting.Key, value); err != nil {
			t.Fatalf("ApplySetting(%q, %q) error = %v", setting.Key, value, err)
		}
		if got, _ := copy.SettingValue(setting.Key); got != value {
			t.Fatalf("round trip %q: %q -> %q", setting.Key, value, got)
		}
	}
}

func TestSettingValueRedactsSecret(t *testing.T) {
	cfg := Default()
	cfg.Subscriptions.ProxyURL = "socks5://user:pass@127.0.0.1:1080"
	value, err := cfg.SettingValue("subscriptions.proxy_url")
	if err != nil {
		t.Fatal(err)
	}
	if value != SecretPlaceholder || strings.Contains(value, "pass") {
		t.Fatalf("secret value = %q", value)
	}
}

func TestApplySettingRejectsInvalidValues(t *testing.T) {
	cfg := Default()
	for _, tc := range []struct{ key, value string }{
		{"healthcheck.concurrency", "not-a-number"},
		{"healthcheck.active_interval", "soon"},
		{"logging.level", "verbose"},
		{"nope.nope", "x"},
	} {
		var copy Config = cfg
		if err := copy.ApplySetting(tc.key, tc.value); err == nil {
			t.Fatalf("ApplySetting(%q, %q) accepted an invalid value", tc.key, tc.value)
		}
	}
}

func TestApplySettingEmptyListenCaughtByValidate(t *testing.T) {
	cfg := Default()
	if err := cfg.ApplySetting("socks5.listen", ""); err != nil {
		t.Fatalf("ApplySetting() error = %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted an empty listen address")
	}
}

func TestApplySettingThenValidateCrossField(t *testing.T) {
	cfg := Default()
	// Cooldown maximum below initial must fail whole-config validation even
	// though each value parses on its own.
	if err := cfg.ApplySetting("selector.cooldown.maximum", "1s"); err != nil {
		t.Fatalf("ApplySetting() error = %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("cross-field validator accepted maximum < initial")
	}
}
