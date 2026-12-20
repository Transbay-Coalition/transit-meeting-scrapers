package directed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DecodeResult reads one bounded result and validates its coverage declaration.
func DecodeResult(data []byte) (Result, error) {
	if len(data) > MaxOutputFrame {
		return Result{}, errors.New("directed result exceeds its size limit")
	}
	wire := struct {
		Result
		Complete *bool `json:"complete"`
	}{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return Result{}, fmt.Errorf("decode directed result: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Result{}, errors.New("unexpected data after directed result")
	}
	if wire.Complete == nil {
		return Result{}, errors.New("directed result requires a boolean complete field")
	}
	wire.Result.Complete = *wire.Complete
	if wire.Result.Complete && len(wire.Problems) != 0 {
		return Result{}, errors.New("complete directed result cannot have top-level problems")
	}
	if !wire.Result.Complete && len(wire.Problems) == 0 {
		return Result{}, errors.New("incomplete directed result requires a top-level problem")
	}
	for i, problem := range wire.Problems {
		if strings.TrimSpace(problem.Scope) == "" || strings.TrimSpace(problem.Detail) == "" {
			return Result{}, fmt.Errorf("directed top-level problem %d requires a scope and detail", i+1)
		}
	}
	return wire.Result, nil
}
