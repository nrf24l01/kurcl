package rpc

import (
	"context"
	"strings"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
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
	result, err := s.deps.Config.ReloadConfig(ctx, req.GetYaml())
	if err != nil {
		return nil, statusError(ctx, "ConfigService.Reload", err)
	}
	safeWarnings := make([]string, 0, len(result.Warnings))
	for _, warning := range result.Warnings {
		safeWarnings = append(safeWarnings, sanitizeMessage(warning))
	}
	return &kurclv1.ReloadConfigResponse{
		Applied:         result.Applied,
		Warnings:        strings.Join(safeWarnings, "; "),
		Status:          statusToProto(result.Status),
		Revision:        result.Revision,
		ApplyState:      configApplyStateToProto(result.ApplyState),
		RestartRequired: append([]string(nil), result.RestartRequired...),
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
			})
		}
		out = append(out, &kurclv1.ConfigCategory{Name: category.Name, Label: category.Label, Fields: fields})
	}
	return out
}
