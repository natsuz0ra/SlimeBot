package domain

import "testing"

func TestCanonicalToolArgumentsKeepsExactNumbersAndInvalidInput(t *testing.T) {
	const input = ` { "z": [{"b": null, "a": true}], "a": 9007199254740993 } `
	const canonical = `{"a":9007199254740993,"z":[{"a":true,"b":null}]}`
	if got := CanonicalToolArguments(input); got != canonical || CanonicalToolArguments(got) != canonical {
		t.Fatalf("canonical arguments = %q", got)
	}
	for _, invalid := range []string{`{"a":`, `{} {}`, "  "} {
		if got := CanonicalToolArguments(invalid); got != invalid {
			t.Errorf("invalid arguments changed from %q to %q", invalid, got)
		}
	}
}
