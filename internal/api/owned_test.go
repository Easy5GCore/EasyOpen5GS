package api

import (
	"encoding/json"
	"testing"
)

// Every registered write operation is either in an owned area or
// explicitly exempt, so a new endpoint has to decide (owned.go).
func TestEveryWriteIsOwnedOrExempt(t *testing.T) {
	b, err := OpenAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Area        string `json:"x-owned-area"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for path, ops := range spec.Paths {
		for method, op := range ops {
			seen[op.OperationID] = true
			if method == "get" || method == "head" {
				if _, ok := ownedOps[op.OperationID]; ok {
					t.Errorf("%s %s (%s) reads but is listed as owned", method, path, op.OperationID)
				}
				continue
			}
			_, owned := ownedOps[op.OperationID]
			why, exempt := exemptOps[op.OperationID]
			switch {
			case owned && exempt:
				t.Errorf("%s %s (%s) is both owned and exempt", method, path, op.OperationID)
			case !owned && !exempt:
				t.Errorf("%s %s (%s) writes: add it to ownedOps or exemptOps in owned.go", method, path, op.OperationID)
			case exempt && why == "":
				t.Errorf("%s %s (%s) is exempt without a reason", method, path, op.OperationID)
			case owned && op.Area == "":
				t.Errorf("%s %s (%s) is owned but carries no guard", method, path, op.OperationID)
			}
		}
	}
	for id := range ownedOps {
		if !seen[id] {
			t.Errorf("ownedOps lists %s, which is not an operation", id)
		}
	}
	for id := range exemptOps {
		if !seen[id] {
			t.Errorf("exemptOps lists %s, which is not an operation", id)
		}
	}
}
