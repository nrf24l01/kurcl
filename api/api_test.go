package api_test

import (
	"testing"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestKurclV1ServicesAreComplete(t *testing.T) {
	tests := []struct {
		file      protoreflect.FileDescriptor
		service   string
		methods   []string
		streaming []string
	}{
		{
			file:    kurclv1.File_kurcl_v1_daemon_proto,
			service: "DaemonService",
			methods: []string{"GetStatus", "GetSnapshot", "Connect", "Disconnect", "Reconnect", "SetRoutingPolicy"},
		},
		{
			file:      kurclv1.File_kurcl_v1_node_proto,
			service:   "NodeService",
			methods:   []string{"List", "Get", "Add", "Select", "Enable", "Disable", "Test", "Diagnose"},
			streaming: []string{"Test", "Diagnose"},
		},
		{
			file:      kurclv1.File_kurcl_v1_subscription_proto,
			service:   "SubscriptionService",
			methods:   []string{"List", "Add", "Edit", "Remove", "Enable", "Disable", "Refresh"},
			streaming: []string{"Refresh"},
		},
		{
			file:    kurclv1.File_kurcl_v1_core_proto,
			service: "CoreService",
			methods: []string{"Status", "Version", "Capabilities", "GetDiagnostics", "Restart"},
		},
		{
			file:    kurclv1.File_kurcl_v1_config_proto,
			service: "ConfigService",
			methods: []string{"GetConfig", "Reload", "Update"},
		},
		{
			file:      kurclv1.File_kurcl_v1_monitor_proto,
			service:   "MonitorService",
			methods:   []string{"WatchEvents", "WatchTraffic", "WatchLogs"},
			streaming: []string{"WatchEvents", "WatchTraffic", "WatchLogs"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.service, func(t *testing.T) {
			if got := tt.file.Package(); got != "kurcl.v1" {
				t.Fatalf("package = %q, want kurcl.v1", got)
			}
			service := tt.file.Services().ByName(protoreflect.Name(tt.service))
			if service == nil {
				t.Fatalf("%s service missing", tt.service)
			}
			if got := service.Methods().Len(); got != len(tt.methods) {
				t.Fatalf("%s method count = %d, want %d", tt.service, got, len(tt.methods))
			}
			for _, methodName := range tt.methods {
				method := service.Methods().ByName(protoreflect.Name(methodName))
				if method == nil {
					t.Fatalf("%s.%s missing", tt.service, methodName)
				}
				wantStreaming := contains(tt.streaming, methodName)
				if method.IsStreamingClient() || method.IsStreamingServer() != wantStreaming {
					t.Fatalf("%s.%s streaming flags = client:%v server:%v, want server:%v",
						tt.service, methodName, method.IsStreamingClient(), method.IsStreamingServer(), wantStreaming)
				}
			}
		})
	}
}

func TestKurclV1RedactionAndDetailFields(t *testing.T) {
	fieldError := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("FieldError")
	if fieldError == nil || fieldError.Fields().ByName("redacted") == nil {
		t.Fatalf("FieldError.redacted missing")
	}

	connection := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("NodeConnection")
	if connection == nil {
		t.Fatalf("NodeConnection missing")
	}
	for _, field := range []string{
		"reality_public_key", "reality_short_id", "transport_service_name", "headers", "protocol_options",
	} {
		if connection.Fields().ByName(protoreflect.Name(field)) == nil {
			t.Errorf("NodeConnection.%s missing", field)
		}
	}

	health := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("HealthCheckResult")
	for _, field := range []string{"samples_total", "samples_failed", "samples", "failure_reason", "outcome", "expected_status", "failure_code"} {
		if health.Fields().ByName(protoreflect.Name(field)) == nil {
			t.Errorf("HealthCheckResult.%s missing", field)
		}
	}

	diagnostics := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("CoreDiagnostics")
	for _, field := range []string{"installed_version", "required_version", "version_detection_error", "version_check", "capabilities"} {
		if diagnostics.Fields().ByName(protoreflect.Name(field)) == nil {
			t.Errorf("CoreDiagnostics.%s missing", field)
		}
	}

	capability := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("CapabilityStatus")
	for _, field := range []string{"support", "availability", "reason", "name"} {
		if capability.Fields().ByName(protoreflect.Name(field)) == nil {
			t.Errorf("CapabilityStatus.%s missing", field)
		}
	}

	logEntry := kurclv1.File_kurcl_v1_common_proto.Messages().ByName("LogEntry")
	if logEntry.Fields().ByName("sequence") == nil {
		t.Errorf("LogEntry.sequence missing; WatchLogs cursors cannot advance")
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
