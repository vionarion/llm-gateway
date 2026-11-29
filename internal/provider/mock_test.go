package provider

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestMockChatCompletionSuccess(t *testing.T) {
	m := NewMock("m1", 0, 0)
	req, err := DecodeChatRequest([]byte(`{"model":"x","messages":[{"role":"user","content":"hello world"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := m.ChatCompletion(context.Background(), req, "x")
	if err != nil {
		t.Fatalf("ChatCompletion() error = %v", err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("StatusCode = %d, want 200", resp.StatusCode)
	}
	if resp.Usage.TotalTokens == 0 {
		t.Fatal("expected non-zero token usage")
	}
}

func TestMockAlwaysFail(t *testing.T) {
	m := NewMock("m1", 0, 0)
	m.AlwaysFail = true
	req, _ := DecodeChatRequest([]byte(`{"model":"x","messages":[]}`))

	_, err := m.ChatCompletion(context.Background(), req, "x")
	if err == nil {
		t.Fatal("expected error when AlwaysFail is set")
	}
	var re *RetryableError
	if ok := asRetryable(err, &re); !ok {
		t.Fatalf("expected a *RetryableError, got %T: %v", err, err)
	}
}

func TestMockChatCompletionStream(t *testing.T) {
	m := NewMock("m1", 0, 0)
	req, _ := DecodeChatRequest([]byte(`{"model":"x","messages":[{"role":"user","content":"hi"}]}`))

	body, status, err := m.ChatCompletionStream(context.Background(), req, "x")
	if err != nil {
		t.Fatalf("ChatCompletionStream() error = %v", err)
	}
	if status != 200 {
		t.Fatalf("status = %d, want 200", status)
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("expected non-empty SSE stream")
	}
	if !strings.Contains(string(data), "data: ") || !strings.Contains(string(data), "[DONE]") {
		t.Fatalf("stream did not look like SSE: %q", string(data))
	}
}

func asRetryable(err error, target **RetryableError) bool {
	re, ok := err.(*RetryableError)
	if ok {
		*target = re
	}
	return ok
}
