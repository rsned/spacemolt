package main

import (
	"context"
	"errors"
	"testing"

	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/service"
)

type countingModel struct{ calls int }

func (c *countingModel) Name() string { return "counting" }
func (c *countingModel) Tier() string { return "gemini" }
func (c *countingModel) Complete(context.Context, model.Request) (model.Response, error) {
	c.calls++
	return model.Response{Text: "ok", InputTokens: 100, OutputTokens: 10}, nil
}

// A paid model past --max-paid-calls must not reach the API.
func TestCappedModelStopsAtMax(t *testing.T) {
	inner := &countingModel{}
	m := &cappedModel{inner: inner, max: 2}
	for range 2 {
		if _, err := m.Complete(context.Background(), model.Request{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Complete(context.Background(), model.Request{}); !errors.Is(err, errPaidCap) {
		t.Fatalf("third call err = %v, want errPaidCap", err)
	}
	if inner.calls != 2 || m.refused != 1 || m.in != 200 || m.out != 20 {
		t.Errorf("inner calls %d refused %d in %d out %d", inner.calls, m.refused, m.in, m.out)
	}
}

func TestNewCappedGeminiNeedsCap(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test")
	if _, err := newCappedGemini(service.Config{}, "gemini-x", 0); err == nil {
		t.Error("cap 0: want error")
	}
	if _, err := newCappedGemini(service.Config{}, "", 5); err == nil {
		t.Error("no model id: want error")
	}
	if _, err := newCappedGemini(service.Config{}, "gemini-x", 5); err != nil {
		t.Errorf("valid: %v", err)
	}
}
