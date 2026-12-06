package tui

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// summarizeConfig extracts the settings users need to inspect without turning
// the TUI into a config editor. The YAML comes from ConfigService.GetConfig and
// is already redacted by the daemon.
func summarizeConfig(text string) (lines []string) {
	defer func() {
		for i := range lines {
			lines[i] = sanitizeLine(lines[i])
		}
	}()
	if strings.TrimSpace(text) == "" {
		return []string{"config not loaded"}
	}
	var root map[string]any
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		lines = append(lines, "config summary: unable to parse redacted YAML")
		return lines
	}
	if core := mapValue(root, "core"); core != nil {
		lines = append(lines, "core.type: "+valueOr(scalarString(core["type"]), "—"))
		if binary := scalarString(core["binary"]); binary != "—" {
			lines = append(lines, "core.binary: "+binary)
		}
	}
	if daemon := mapValue(root, "daemon"); daemon != nil {
		lines = append(lines, "auto_connect: "+valueOr(scalarString(daemon["auto_connect"]), "—"))
	}
	if socks := mapValue(root, "socks5"); socks != nil {
		listen := valueOr(scalarString(socks["listen"]), "—")
		port := valueOr(scalarString(socks["port"]), "—")
		lines = append(lines, "socks5 listen: "+listen+":"+port)
	}
	if subs := mapValue(root, "subscriptions"); subs != nil {
		lines = append(lines, "subscription refresh: "+valueOr(scalarString(subs["refresh_interval"]), "—")+" ("+valueOr(scalarString(subs["fetch_mode"]), "—")+")")
	}
	if hc := mapValue(root, "healthcheck"); hc != nil {
		lines = append(lines, fmt.Sprintf("healthcheck: active %s, standby %s, concurrency %s, failures %s, max age %s",
			valueOr(scalarString(hc["active_interval"]), "—"),
			valueOr(scalarString(hc["standby_interval"]), "—"),
			valueOr(scalarString(hc["concurrency"]), "—"),
			valueOr(scalarString(hc["failure_threshold"]), "—"),
			valueOr(scalarString(hc["max_result_age"]), "—"),
		))
		for _, name := range []string{"vpn_connect", "fallback_connect", "ping"} {
			check := mapValue(hc, name)
			if check == nil {
				continue
			}
			parts := []string{"url " + valueOr(scalarString(check["url"]), "—")}
			if v := scalarString(check["expected_status"]); v != "—" {
				parts = append(parts, "status "+v)
			}
			if v := scalarString(check["timeout"]); v != "—" {
				parts = append(parts, "timeout "+v)
			}
			if v := scalarString(check["samples"]); v != "—" {
				parts = append(parts, "samples "+v)
			}
			if v := scalarString(check["aggregation"]); v != "—" {
				parts = append(parts, "aggregation "+v)
			}
			lines = append(lines, "  "+name+": "+strings.Join(parts, ", "))
		}
	}
	if logging := mapValue(root, "logging"); logging != nil {
		lines = append(lines, "logging: "+valueOr(scalarString(logging["level"]), "—")+"/"+valueOr(scalarString(logging["format"]), "—"))
	}
	return lines
}

func mapValue(root map[string]any, key string) map[string]any {
	if root == nil {
		return nil
	}
	switch m := root[key].(type) {
	case map[string]any:
		return m
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[fmt.Sprint(k)] = v
		}
		return out
	default:
		return nil
	}
}

func valueOr(v, fallback string) string {
	if v == "" || v == "—" {
		return fallback
	}
	return v
}
