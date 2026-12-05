package api_test

import (
	"testing"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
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
			methods: []string{"GetStatus", "GetSnapshot", "Connect", "Disconnect", "Reconnect"},
		},
		{
			file:      kurclv1.File_kurcl_v1_node_proto,
			service:   "NodeService",
			methods:   []string{"List", "Get", "Add", "Select", "Enable", "Disable", "Test"},
			streaming: []string{"Test"},
		},
		{
			file:      kurclv1.File_kurcl_v1_subscription_proto,
			service:   "SubscriptionService",
			methods:   []string{"List", "Add", "Remove", "Enable", "Disable", "Refresh"},
			streaming: []string{"Refresh"},
		},
		{
			file:    kurclv1.File_kurcl_v1_core_proto,
			service: "CoreService",
			methods: []string{"Status", "Version", "Capabilities", "Restart"},
		},
		{
			file:    kurclv1.File_kurcl_v1_config_proto,
			service: "ConfigService",
			methods: []string{"GetConfig", "Reload"},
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

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
