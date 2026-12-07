package rpc

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/rpc/rpctest"
)

func TestConfigUpdateForwardsTypedFields(t *testing.T) {
	fake := rpctest.New()
	fake.ConfigUpdateValue = contract.ConfigUpdateResult{
		Saved:           true,
		Revision:        4,
		ApplyState:      contract.ConfigRestartRequired,
		RestartRequired: []string{"logging"},
		Warnings:        []string{"saved"},
		View:            contract.ConfigView{YAML: "logging:\n  level: debug\n", Revision: 4},
	}
	server := &configServer{deps: contract.Dependencies{Config: fake}}
	resp, err := server.Update(context.Background(), &kurclv1.UpdateConfigRequest{
		ExpectedRevision: 3,
		Updates: []*kurclv1.ConfigFieldUpdate{
			{Key: "logging.level", Value: "debug"},
			{Key: "socks5.port", Value: "1081"},
		},
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if !resp.GetSaved() || resp.GetRevision() != 4 {
		t.Fatalf("response = %+v", resp)
	}
	if resp.GetApplyState() != kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED {
		t.Fatalf("apply state = %v", resp.GetApplyState())
	}
	if len(resp.GetRestartRequired()) != 1 || resp.GetRestartRequired()[0] != "logging" {
		t.Fatalf("restart required = %v", resp.GetRestartRequired())
	}
	if len(fake.ConfigUpdates) != 2 || fake.ConfigUpdates[1].Value != "1081" {
		t.Fatalf("forwarded updates = %+v", fake.ConfigUpdates)
	}
	if resp.GetYaml() != "logging:\n  level: debug\n" {
		t.Fatalf("yaml = %q", resp.GetYaml())
	}
}

func TestConfigUpdateConflictMapsToAborted(t *testing.T) {
	fake := rpctest.New()
	fake.ConfigUpdateErr = contract.ErrConfigConflict
	server := &configServer{deps: contract.Dependencies{Config: fake}}
	_, err := server.Update(context.Background(), &kurclv1.UpdateConfigRequest{
		ExpectedRevision: 1,
		Updates:          []*kurclv1.ConfigFieldUpdate{{Key: "logging.level", Value: "debug"}},
	})
	if err == nil {
		t.Fatal("conflict not reported")
	}
	if status.Code(err) != codes.Aborted {
		t.Fatalf("code = %v, want Aborted", status.Code(err))
	}
}

func TestConfigUpdateValidationMapsToInvalidArgument(t *testing.T) {
	fake := rpctest.New()
	fake.ConfigUpdateErr = errors.Join(contract.ErrConfigValidation, errors.New("bad duration"))
	server := &configServer{deps: contract.Dependencies{Config: fake}}
	_, err := server.Update(context.Background(), &kurclv1.UpdateConfigRequest{
		Updates: []*kurclv1.ConfigFieldUpdate{{Key: "logging.level", Value: "x"}},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument", status.Code(err))
	}
}
