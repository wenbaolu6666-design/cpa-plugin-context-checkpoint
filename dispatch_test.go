package main

import (
	"strings"
	"testing"
)

func TestParseConfigYAMLTypes(t *testing.T) {
	raw := []byte("enabled: false\ninclude_models: [\"aws-*\", \"step-plan/*\"]\nexclude_models: [\"xing*\"]\nmax_checkpoint_bytes: 32768\nmax_user_messages: 5\nmax_user_message_runes: 6000\ncheckpoint_ttl_hours: 48\nmax_sessions: 512\nlog_restores: false\n")
	cfg := parseConfig(raw)
	if cfg.Enabled {
		t.Fatal("expected enabled=false")
	}
	if cfg.LogRestores {
		t.Fatal("expected log_restores=false")
	}
	if len(cfg.IncludeModels) != 2 || cfg.IncludeModels[0] != "aws-*" {
		t.Fatalf("unexpected include_models: %v", cfg.IncludeModels)
	}
	if len(cfg.ExcludeModels) != 1 || cfg.ExcludeModels[0] != "xing*" {
		t.Fatalf("unexpected exclude_models: %v", cfg.ExcludeModels)
	}
	if cfg.MaxCheckpointBytes != 32768 || cfg.MaxUserMessages != 5 || cfg.MaxUserMessageRunes != 6000 || cfg.MaxSessions != 512 {
		t.Fatalf("unexpected numeric config: %+v", cfg)
	}
	if cfg.CheckpointTTL.Hours() != 48 {
		t.Fatalf("unexpected ttl: %v", cfg.CheckpointTTL)
	}
}

func TestParseConfigCommaSeparatedBackwardCompatibility(t *testing.T) {
	cfg := parseConfig([]byte("include_models: aws-*, step-plan/*\nexclude_models: xing*\n"))
	if len(cfg.IncludeModels) != 2 || len(cfg.ExcludeModels) != 1 {
		t.Fatalf("unexpected lists: %v %v", cfg.IncludeModels, cfg.ExcludeModels)
	}
}

func TestRegistrationConfigFieldsAreDocumented(t *testing.T) {
	fields := registration([]string{"*", "aws-quickwork-smart"}).Metadata.ConfigFields
	if len(fields) != 9 {
		t.Fatalf("expected 9 config fields, got %d", len(fields))
	}
	for _, field := range fields {
		if field.Name == "" || field.Type == "" || field.Default == "" {
			t.Fatalf("incomplete field metadata: %+v", field)
		}
		if len(strings.TrimSpace(field.Description)) < 20 {
			t.Fatalf("field %s needs a useful description", field.Name)
		}
	}
}
