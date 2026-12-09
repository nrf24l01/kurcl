package daemon

import "testing"

func TestConfigAccessorReturnsCurrent(t *testing.T) {
	svc := &Service{}
	svc.setConfig(Config{ConfigPath: "/tmp/kurcl/config.yaml"})
	if got := svc.config().ConfigPath; got != "/tmp/kurcl/config.yaml" {
		t.Fatalf("config path = %q", got)
	}
	next := svc.config()
	next.ConfigPath = "/tmp/other.yaml"
	svc.setConfig(next)
	if got := svc.config().ConfigPath; got != "/tmp/other.yaml" {
		t.Fatalf("after set, config path = %q", got)
	}
}
