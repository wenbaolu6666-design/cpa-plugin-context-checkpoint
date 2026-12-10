package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func encodeBody(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return raw
}

func threadHeaders(thread string) map[string][]string {
	return map[string][]string{"Thread-Id": {thread}}
}

func TestResponsesCompactionRestore(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	first := encodeBody(t, map[string]any{
		"model": "step-5",
		"input": []any{
			map[string]any{"type": "message", "role": "developer", "content": "BASE"},
			map[string]any{"type": "message", "role": "user", "content": "Remember SECRET-7788"},
		},
	})
	if _, changed := store.Process(threadHeaders("thread-1"), nil, first); changed {
		t.Fatal("first request must not be modified")
	}
	second := encodeBody(t, map[string]any{
		"model": "step-5",
		"input": []any{
			map[string]any{"type": "message", "role": "developer", "content": "BASE"},
			map[string]any{"type": "message", "role": "user", "content": "continue"},
		},
	})
	modified, changed := store.Process(threadHeaders("thread-1"), nil, second)
	if !changed {
		t.Fatal("expected checkpoint restoration after history wipe")
	}
	if !strings.Contains(string(modified), "SECRET-7788") {
		t.Fatalf("expected restored task, got %s", string(modified))
	}
}

func TestChatCompactionRestore(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	first := encodeBody(t, map[string]any{
		"model": "raw-api-model",
		"messages": []any{
			map[string]any{"role": "system", "content": "BASE"},
			map[string]any{"role": "user", "content": "Remember SECRET-CHAT"},
		},
	})
	store.Process(threadHeaders("thread-chat"), nil, first)
	second := encodeBody(t, map[string]any{
		"model": "raw-api-model",
		"messages": []any{
			map[string]any{"role": "system", "content": "BASE"},
			map[string]any{"role": "user", "content": "continue"},
		},
	})
	modified, changed := store.Process(threadHeaders("thread-chat"), nil, second)
	if !changed || !strings.Contains(string(modified), "SECRET-CHAT") {
		t.Fatalf("expected chat checkpoint restoration, changed=%t body=%s", changed, string(modified))
	}
}

func TestNormalHistoryNotModified(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	first := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "TASK"}}})
	store.Process(threadHeaders("thread-1"), nil, first)
	second := encodeBody(t, map[string]any{"input": []any{
		map[string]any{"type": "message", "role": "user", "content": "TASK"},
		map[string]any{"type": "message", "role": "assistant", "content": "WORKING"},
		map[string]any{"type": "message", "role": "user", "content": "continue"},
	}})
	if _, changed := store.Process(threadHeaders("thread-1"), nil, second); changed {
		t.Fatal("normal history must not be modified")
	}
}

func TestThreadIsolation(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	first := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "TASK-ONE"}}})
	store.Process(threadHeaders("thread-1"), nil, first)
	second := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "continue"}}})
	if _, changed := store.Process(threadHeaders("thread-2"), nil, second); changed {
		t.Fatal("different threads must not share checkpoints")
	}
}

func TestHeadTruncationKeepsTask(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	cfg.MaxUserMessageRunes = 100
	store := newCheckpointStore(cfg)
	task := "SECRET-HEAD " + strings.Repeat("x", 2000)
	first := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": task}}})
	store.Process(threadHeaders("thread-1"), nil, first)
	second := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "continue"}}})
	modified, changed := store.Process(threadHeaders("thread-1"), nil, second)
	if !changed || !strings.Contains(string(modified), "SECRET-HEAD") {
		t.Fatalf("expected task head to survive truncation, changed=%t", changed)
	}
}

func TestModelFilter(t *testing.T) {
	cfg := defaultConfig()
	cfg.ExcludeModels = []string{"step-plan/*"}
	if cfg.AllowsModel("step-plan/step-5-research") {
		t.Fatal("excluded model must be rejected")
	}
	if !cfg.AllowsModel("aws-quickwork-smart") {
		t.Fatal("non-excluded model must be allowed")
	}
}
