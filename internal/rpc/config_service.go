package rpc

import (
	"context"
	"strings"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
)

type configServer struct {
	kurclv1.UnimplementedConfigServiceServer
	deps contract.Dependencies
}

func (s *configServer) GetConfig(ctx context.Context, _ *kurclv1.GetConfigRequest) (*kurclv1.GetConfigResponse, error) {
	view, err := s.deps.Config.GetConfig(ctx)
	if err != nil {
		return nil, statusError(ctx, "ConfigService.GetConfig", err)
	}
	warnings := make([]string, 0, len(view.Warnings))
	for _, warning := range view.Warnings {
		warnings = append(warnings, sanitizeMessage(warning))
	}
	return &kurclv1.GetConfigResponse{
		Yaml:            view.YAML,
		Path:            view.Path,
		Warnings:        warnings,
		Revision:        view.Revision,
		ReadOnly:        view.ReadOnly,
		Categories:      configCategoriesToProto(view.Categories),
		Status:          configApplyStateToProto(view.Status),
		RestartRequired: append([]string(nil), view.RestartRequired...),
	}, nil
}

func (s *configServer) Reload(ctx context.Context, req *kurclv1.ReloadConfigRequest) (*kurclv1.ReloadConfigResponse, error) {
	result, err := s.deps.Config.ReloadConfig(ctx, req.GetYaml(), req.GetConfirmDisruptive())
	if err != nil {
		return nil, statusError(ctx, "ConfigService.Reload", err)
	}
	safeWarnings := make([]string, 0, len(result.Warnings))
	for _, warning := range result.Warnings {
		safeWarnings = append(safeWarnings, sanitizeMessage(warning))
	}
	return &kurclv1.ReloadConfigResponse{
		Applied:              result.Applied,
		Warnings:             strings.Join(safeWarnings, "; "),
		Status:               statusToProto(result.Status),
		Revision:             result.Revision,
		ApplyState:           configApplyStateToProto(result.ApplyState),
		RestartRequired:      append([]string(nil), result.RestartRequired...),
		RequiresConfirmation: result.RequiresConfirmation,
		Disruptive:           append([]string(nil), result.Disruptive...),
	}, nil
}

func configCategoriesToProto(categories []contract.ConfigCategory) []*kurclv1.ConfigCategory {
	out := make([]*kurclv1.ConfigCategory, 0, len(categories))
	for _, category := range categories {
		fields := make([]*kurclv1.ConfigField, 0, len(category.Fields))
		for _, field := range category.Fields {
			fields = append(fields, &kurclv1.ConfigField{
				Key:      field.Key,
				Label:    field.Label,
				Value:    sanitizeMessage(field.Value),
				ReadOnly: field.ReadOnly,
				Secret:   field.Secret,
				Kind:     field.Kind,
				Options:  append([]string(nil), field.Options...),
			})
		}
		out = append(out, &kurclv1.ConfigCategory{Name: category.Name, Label: category.Label, Fields: fields})
	}
	return out
}

func (s *configServer) Update(ctx context.Context, req *kurclv1.UpdateConfigRequest) (*kurclv1.UpdateConfigResponse, error) {
	updates := make([]contract.ConfigUpdate, 0, len(req.GetUpdates()))
	for _, update := range req.GetUpdates() {
		updates = append(updates, contract.ConfigUpdate{Key: update.GetKey(), Value: update.GetValue()})
	}
	result, err := s.deps.Config.UpdateConfig(ctx, req.GetExpectedRevision(), updates)
	if err != nil {
		return nil, statusError(ctx, "ConfigService.Update", err)
	}
	warnings := make([]string, 0, len(result.Warnings)+len(result.RestartRequired))
	for _, item := range result.RestartRequired {
		warnings = append(warnings, "restart required: "+item)
	}
	for _, warning := range result.Warnings {
		warnings = append(warnings, sanitizeMessage(warning))
	}
	return &kurclv1.UpdateConfigResponse{
		Saved:           result.Saved,
		Revision:        result.Revision,
		Warnings:        warnings,
		ApplyState:      configApplyStateToProto(result.ApplyState),
		RestartRequired: append([]string(nil), result.RestartRequired...),
		Yaml:            result.View.YAML,
		Categories:      configCategoriesToProto(result.View.Categories),
		Status:          statusToProto(result.Status),
	}, nil
}
