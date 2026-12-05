package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/render"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// Fixed is a model that always gives the same answer: the same line for a
// reply contract and the same choice for a choice contract. It lets the eval
// pipeline be exercised without a language model.
type Fixed struct{ name, line, choice string }

// NewFixed returns a Fixed model.
func NewFixed(name, line, choice string) *Fixed {
	return &Fixed{name: name, line: line, choice: choice}
}

// Name returns the model name.
func (f *Fixed) Name() string { return f.name }

// Tier is "local": a fixed model costs nothing.
func (f *Fixed) Tier() string { return model.TierLocal }

// Complete returns the fixed answer.
func (f *Fixed) Complete(_ context.Context, r model.Request) (model.Response, error) {
	text := f.line
	if r.Contract == render.ContractChoice {
		b, _ := json.Marshal(map[string]string{"choice": f.choice})
		text = string(b)
	}
	return model.Response{Text: text, Model: f.name}, nil
}
