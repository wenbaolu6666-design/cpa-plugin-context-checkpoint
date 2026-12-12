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

func TestNormalizeAgentMessagesPreservesTask(t *testing.T) {
	body := encodeBody(t, map[string]any{
		"input": []any{
			map[string]any{"type": "message", "role": "developer", "content": "BASE"},
			map[string]any{
				"type":      "agent_message",
				"author":    "/root",
				"recipient": "/root/worker",
				"content": []any{
					map[string]any{"type": "input_text", "text": "Message Type: NEW_TASK\nPayload:\n"},
					map[string]any{"type": "encrypted_content", "encrypted_content": "Read A & B. Do not edit."},
				},
				"internal_chat_message_metadata_passthrough": map[string]any{"turn_id": "hidden"},
			},
		},
	})
	modified, changed := normalizeAgentMessages(body)
	if !changed {
		t.Fatal("expected agent_message normalization")
	}
	var doc map[string]any
	if err := json.Unmarshal(modified, &doc); err != nil {
		t.Fatal(err)
	}
	items := doc["input"].([]any)
	item := items[1].(map[string]any)
	if item["type"] != "message" || item["role"] != "user" {
		t.Fatalf("unexpected normalized item: %+v", item)
	}
	if _, ok := item["author"]; ok {
		t.Fatal("author metadata must be removed")
	}
	if _, ok := item["recipient"]; ok {
		t.Fatal("recipient metadata must be removed")
	}
	if _, ok := item["internal_chat_message_metadata_passthrough"]; ok {
		t.Fatal("internal metadata must be removed")
	}
	content := item["content"].([]any)
	secret := content[1].(map[string]any)
	if secret["type"] != "input_text" || secret["text"] != "Read A & B. Do not edit." {
		t.Fatalf("task content was not preserved: %+v", secret)
	}
	if _, ok := secret["encrypted_content"]; ok {
		t.Fatal("encrypted_content field must be removed")
	}
}

func TestAgentMessageTaskCanBeCheckpointed(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	first := encodeBody(t, map[string]any{
		"input": []any{map[string]any{
			"type": "agent_message",
			"content": []any{
				map[string]any{"type": "input_text", "text": "Message Type: NEW_TASK\nPayload:\n"},
				map[string]any{"type": "encrypted_content", "encrypted_content": "SUBAGENT_TASK_8842"},
			},
		}},
	})
	store.Process(threadHeaders("thread-agent"), nil, first)
	second := encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "continue"}}})
	modified, changed := store.Process(threadHeaders("thread-agent"), nil, second)
	if !changed || !strings.Contains(string(modified), "SUBAGENT_TASK_8842") {
		t.Fatalf("expected normalized agent task to be restored, changed=%t body=%s", changed, string(modified))
	}
}

func TestProcessReturnsNormalizedAgentMessage(t *testing.T) {
	cfg := defaultConfig()
	cfg.LogRestores = false
	store := newCheckpointStore(cfg)
	body := encodeBody(t, map[string]any{"input": []any{map[string]any{
		"type": "agent_message",
		"content": []any{
			map[string]any{"type": "input_text", "text": "Message Type: NEW_TASK\nPayload:\n"},
			map[string]any{"type": "encrypted_content", "encrypted_content": "PROCESS_CHANGED_OK_4421"},
		},
	}}})
	modified, changed := store.Process(threadHeaders("thread-process-agent"), nil, body)
	if !changed {
		t.Fatal("Process must report the normalized body as changed")
	}
	if !strings.Contains(string(modified), "PROCESS_CHANGED_OK_4421") || strings.Contains(string(modified), "agent_message") {
		t.Fatalf("normalized task was not returned: %s", string(modified))
	}
}

func TestNormalizeAgentMessagesLeavesChatAndNormalResponsesUntouched(t *testing.T) {
	for _, body := range [][]byte{
		encodeBody(t, map[string]any{"messages": []any{map[string]any{"role": "user", "content": "TASK"}}}),
		encodeBody(t, map[string]any{"input": []any{map[string]any{"type": "message", "role": "user", "content": "TASK"}}}),
	} {
		if modified, changed := normalizeAgentMessages(body); changed || string(modified) != string(body) {
			t.Fatalf("normal request was modified: changed=%t body=%s", changed, string(modified))
		}
	}
}
