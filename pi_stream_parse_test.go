package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDecodePiRecordMessageUpdateMatchesFullJSON(t *testing.T) {
	payload := map[string]any{
		"type": "message_update",
		"message": map[string]any{
			"role": "assistant",
			"content": []any{
				map[string]any{"type": "text", "text": "整段快照 {\"}\"} 与 \\ 反斜杠"},
			},
		},
		"assistantMessageEvent": map[string]any{
			"type":         "text_delta",
			"contentIndex": 2,
			"delta":        "后续\n\"引号\"\\",
			"partial": map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "text", "text": "整段快照后续"},
				},
			},
		},
		"usage":     map[string]any{"input": 1, "output": 2, "reasoning": 3, "totalTokens": 6},
		"messageId": "m1",
	}
	marshaled, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		string(marshaled),
		`{ "assistantMessageEvent" : { "reason":"why", "toolName":"write", "content":"c", "delta":"d", "type":"toolcall_delta", "partial":{"huge":"...}"}, "contentIndex": 0 }, "message" : {"role":"assistant","content":[]}, "typ\u0065" : "message_update", "usage": null }`,
		`{"type":"message_update","message":null,"assistantMessageEvent":null}`,
		`{"type":"message_update","message":{"nested":[{"x":"}"}]},"assistantMessageEvent":{"type":"text_delta","delta":"x"},"extra":{"a":["}]","\"q\""]}}`,
	}
	for i, line := range lines {
		got, ok := decodePiRecord([]byte(line))
		if !ok {
			t.Fatalf("line %d: fast decode failed", i)
		}
		var want piRecord
		if err := json.Unmarshal([]byte(line), &want); err != nil {
			t.Fatalf("line %d: reference unmarshal failed: %v", i, err)
		}
		if want.Type == "message_update" {
			want.Message = nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("line %d mismatch\n got: %+v\nwant: %+v", i, got, want)
		}
	}
}

func TestDecodePiRecordMalformedFallsBackAndFails(t *testing.T) {
	for _, line := range []string{
		`{"type":"message_update","message":{"role":"assistant"},"assistantMessageEvent":{"type":"text_delta","delta":"unterminated}`,
		`{"type":"message_update","message":{"x":"ok"},"assistantMessageEvent":{"type":"text_delta","delta":"x"}`,
		`{"type":"message_update","message":{"x":"ok"},"assistantMessageEvent":{"type":"text_delta","delta":"x"}} trailing}`,
	} {
		if _, ok := decodePiRecord([]byte(line)); ok {
			t.Fatalf("malformed line accepted: %s", line)
		}
	}
}
