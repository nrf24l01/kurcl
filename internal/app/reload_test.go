package app

import (
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/config"
)

func TestClassifyChanges(t *testing.T) {
	base := config.Default()
	cases := []struct {
		name   string
		mutate func(*config.Config)
		key    string
		class  changeClass
	}{
		{"log level", func(c *config.Config) { c.Logging.Level = "debug" }, "logging.level", classInMemory},
		{"log format", func(c *config.Config) { c.Logging.Format = "json" }, "logging.format", classRestartOnly},
		{"health interval", func(c *config.Config) { c.Healthcheck.ActiveInterval = config.Duration(time.Second) }, "healthcheck", classInMemory},
		{"health target", func(c *config.Config) { c.Healthcheck.VPNConnect.URL = "https://example.net/204" }, "healthcheck", classInMemory},
		{"selector timeout", func(c *config.Config) { c.Selector.SelectionTimeout = config.Duration(90 * time.Second) }, "selector", classInMemory},
		{"subscriptions", func(c *config.Config) { c.Subscriptions.MaxAttempts = 4 }, "subscriptions", classInMemory},
		{"listener", func(c *config.Config) { c.SOCKS5.Port = 1081 }, "socks5.listener", classDisruptive},
		{"max nodes", func(c *config.Config) { c.Core.MaxNodes = 64 }, "core.max_nodes", classDisruptive},
		{"core binary", func(c *config.Config) { c.Core.Binary = "/usr/local/bin/mihomo" }, "core.binary", classDisruptive},
		{"core type", func(c *config.Config) { c.Core.Type = "other" }, "core.type", classDisruptive},
		{"auto connect", func(c *config.Config) { c.Daemon.AutoConnect = false }, "daemon.auto_connect", classRestartOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := base
			tc.mutate(&next)
			changes := classifyChanges(base, next)
			found := false
			for _, ch := range changes {
				if ch.Key == tc.key {
					found = true
					if ch.Class != tc.class {
						t.Fatalf("class = %v want %v", ch.Class, tc.class)
					}
					if ch.Detail == "" {
						t.Fatal("change has no detail")
					}
				}
			}
			if !found {
				t.Fatalf("no change reported for %q: %+v", tc.key, changes)
			}
		})
	}
}

func TestClassifyChangesIdenticalIsEmpty(t *testing.T) {
	base := config.Default()
	if got := classifyChanges(base, base); len(got) != 0 {
		t.Fatalf("identical configs produced %+v", got)
	}
}

func TestClassifyChangesOrderIsStable(t *testing.T) {
	base := config.Default()
	next := base
	next.Logging.Level = "debug"
	next.SOCKS5.Port = 1081
	next.Healthcheck.Concurrency = 4

	first := classifyChanges(base, next)
	for i := 0; i < 20; i++ {
		again := classifyChanges(base, next)
		for j := range first {
			if first[j].Key != again[j].Key {
				t.Fatalf("unstable order: %v vs %v", first, again)
			}
		}
	}
}

func TestDisruptiveDetailsOnlyListsDisruptive(t *testing.T) {
	changes := []configChange{
		{Key: "logging.level", Class: classInMemory, Detail: "x"},
		{Key: "socks5.listener", Class: classDisruptive, Detail: "closes connections"},
		{Key: "daemon.auto_connect", Class: classRestartOnly, Detail: "y"},
	}
	got := disruptiveDetails(changes)
	if len(got) != 1 || got[0] != "socks5.listener: closes connections" {
		t.Fatalf("disruptive = %v", got)
	}
	restart := restartOnlyKeys(changes)
	if len(restart) != 1 {
		t.Fatalf("restart-only = %v", restart)
	}
}

func TestRequiresCoreReplacement(t *testing.T) {
	if requiresCoreReplacement([]configChange{{Key: "socks5.listener", Class: classDisruptive}}) {
		t.Fatal("listener change must not require a new core instance")
	}
	if !requiresCoreReplacement([]configChange{{Key: "core.binary", Class: classDisruptive}}) {
		t.Fatal("core.binary must require a new core instance")
	}
}
