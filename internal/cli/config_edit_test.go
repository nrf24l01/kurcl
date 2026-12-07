package cli_test

import (
	"strings"
	"testing"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/cli"
)

func TestConfigSetParsesKeyValuePairs(t *testing.T) {
	fake := &fakeAPI{updateConfig: func(revision uint64, _ []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error) {
		return &kurclv1.UpdateConfigResponse{
			Saved:           true,
			Revision:        revision + 1,
			ApplyState:      kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED,
			RestartRequired: []string{"logging"},
			Warnings:        []string{"saved to /home/u/.config/kurcl/config.yaml; restart kurcld to apply it"},
		}, nil
	}}
	out, errOut, code := runCommand(t, fake, "config", "set", "--expected-revision", "7",
		"logging.level=debug", "socks5.port=1081")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	if fake.updateRevision != 7 {
		t.Fatalf("expected revision = %d, want 7", fake.updateRevision)
	}
	if len(fake.updateFields) != 2 {
		t.Fatalf("updates = %+v", fake.updateFields)
	}
	if fake.updateFields[0].GetKey() != "logging.level" || fake.updateFields[0].GetValue() != "debug" {
		t.Fatalf("update[0] = %+v", fake.updateFields[0])
	}
	if fake.updateFields[1].GetKey() != "socks5.port" || fake.updateFields[1].GetValue() != "1081" {
		t.Fatalf("update[1] = %+v", fake.updateFields[1])
	}
	if !strings.Contains(out, "saved=true") || !strings.Contains(out, "apply_state=RESTART_REQUIRED") {
		t.Fatalf("output = %q", out)
	}
	if !strings.Contains(errOut, "restart kurcld to apply: logging") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestConfigSetRejectsMalformedPair(t *testing.T) {
	fake := &fakeAPI{}
	_, _, code := runCommand(t, fake, "config", "set", "logging.level")
	if code == 0 {
		t.Fatal("expected a non-zero exit for a missing =")
	}
	if len(fake.updateFields) != 0 {
		t.Fatalf("RPC sent for a malformed pair: %+v", fake.updateFields)
	}
}

func TestConfigSettingsListsEditableFields(t *testing.T) {
	fake := &fakeAPI{config: &kurclv1.GetConfigResponse{
		Revision: 2,
		Categories: []*kurclv1.ConfigCategory{{
			Name:  "logging",
			Label: "Logging",
			Fields: []*kurclv1.ConfigField{
				{Key: "logging.level", Label: "Level", Value: "info", Kind: "enum", Options: []string{"debug", "info"}},
				{Key: "subscriptions.proxy_url", Label: "Fetch proxy", Value: "<configured; redacted>", Secret: true},
			},
		}},
	}}
	out, errOut, code := runCommand(t, fake, "config", "settings")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{"[Logging]", "logging.level", "subscriptions.proxy_url", "revision 2"} {
		if !strings.Contains(out+errOut, want) {
			t.Fatalf("output missing %q:\n%s\n%s", want, out, errOut)
		}
	}
}

func TestConfigSetCommandInTree(t *testing.T) {
	root := cli.New(cli.Options{Client: &fakeAPI{}})
	for _, path := range [][]string{{"config", "set"}, {"config", "settings"}, {"core", "install-mihomo"}} {
		cmd, remaining, err := root.Find(path)
		if err != nil || cmd == nil || len(remaining) != 0 {
			t.Errorf("command %v missing: %v %v", path, remaining, err)
		}
	}
}
