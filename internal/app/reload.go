package app

import (
	"fmt"
	"sort"

	"github.com/nrf24l01/kurcl/internal/config"
)

// changeClass describes how one configuration difference reaches the running
// daemon.
type changeClass int

const (
	// classInMemory applies without touching connections or the core.
	classInMemory changeClass = iota
	// classDisruptive applies live but tears down live connections or restarts
	// the mihomo process, so it requires explicit confirmation.
	classDisruptive
	// classRestartOnly cannot be applied to a running daemon at all.
	classRestartOnly
)

func (c changeClass) String() string {
	switch c {
	case classDisruptive:
		return "disruptive"
	case classRestartOnly:
		return "restart-required"
	default:
		return "live"
	}
}

// configChange is one classified difference between two configurations.
type configChange struct {
	// Key is the setting or setting group that changed.
	Key string
	// Class decides whether confirmation is needed and whether it can apply.
	Class changeClass
	// Detail names what the change does, including what it breaks.
	Detail string
}

// classifyChanges reports every difference between two configurations, in a
// stable order, with the class and consequence of each.
func classifyChanges(previous, next config.Config) []configChange {
	var changes []configChange

	if previous.Logging.Level != next.Logging.Level {
		changes = append(changes, configChange{
			Key: "logging.level", Class: classInMemory,
			Detail: fmt.Sprintf("log level becomes %s", next.Logging.Level),
		})
	}
	if previous.Logging.Format != next.Logging.Format {
		changes = append(changes, configChange{
			Key: "logging.format", Class: classRestartOnly,
			Detail: "log format is fixed when the logger is created; restart kurcld",
		})
	}
	if previous.Healthcheck != next.Healthcheck {
		changes = append(changes, configChange{
			Key: "healthcheck", Class: classInMemory,
			Detail: "probe targets, intervals and thresholds are rebuilt; the next probe uses them",
		})
	}
	if previous.Selector != next.Selector {
		changes = append(changes, configChange{
			Key: "selector", Class: classInMemory,
			Detail: "selection timeout, cooldown and failback are rebuilt",
		})
	}
	if previous.Subscriptions != next.Subscriptions {
		changes = append(changes, configChange{
			Key: "subscriptions", Class: classInMemory,
			Detail: "refresh interval and fetch limits are rebuilt",
		})
	}
	if previous.SOCKS5 != next.SOCKS5 {
		changes = append(changes, configChange{
			Key: "socks5.listener", Class: classDisruptive,
			Detail: "the listener moves to " + next.SOCKS5.Address() + "; existing connections through the old listener will be closed",
		})
	}
	if previous.Core.MaxNodes != next.Core.MaxNodes {
		changes = append(changes, configChange{
			Key: "core.max_nodes", Class: classDisruptive,
			Detail: fmt.Sprintf("the core reloads with a %d-node capacity; its probe listeners are re-prepared and open connections are interrupted", next.Core.MaxNodes),
		})
	}
	if previous.Core.Type != next.Core.Type {
		changes = append(changes, configChange{
			Key: "core.type", Class: classDisruptive,
			Detail: fmt.Sprintf("the core backend becomes %s; the running mihomo process is replaced and connections drop", next.Core.Type),
		})
	} else if previous.Core.Binary != next.Core.Binary {
		changes = append(changes, configChange{
			Key: "core.binary", Class: classDisruptive,
			Detail: fmt.Sprintf("the core binary becomes %s; the running mihomo process is replaced and connections drop", next.Core.Binary),
		})
	}
	if previous.Daemon != next.Daemon {
		changes = append(changes, configChange{
			Key: "daemon.auto_connect", Class: classRestartOnly,
			Detail: "auto_connect applies only when the database is first initialized",
		})
	}

	sort.SliceStable(changes, func(i, j int) bool { return changes[i].Key < changes[j].Key })
	return changes
}

// disruptiveDetails returns the human-readable consequence of every disruptive
// change, for the confirmation prompt.
func disruptiveDetails(changes []configChange) []string {
	var out []string
	for _, change := range changes {
		if change.Class != classDisruptive {
			continue
		}
		out = append(out, change.Key+": "+change.Detail)
	}
	return out
}

// restartOnlyKeys lists the changes that cannot be applied live.
func restartOnlyKeys(changes []configChange) []string {
	var out []string
	for _, change := range changes {
		if change.Class != classRestartOnly {
			continue
		}
		out = append(out, change.Key+": "+change.Detail)
	}
	return out
}

// requiresCoreReplacement reports whether the change needs a new core instance.
func requiresCoreReplacement(changes []configChange) bool {
	for _, change := range changes {
		if change.Key == "core.type" || change.Key == "core.binary" {
			return true
		}
	}
	return false
}
