package domain

import "testing"

func TestWireToolArgumentsSanitizesInvalidOrNonObjectJSON(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "valid object canonicalized", in: `{"b": 2, "a": 1}`, want: `{"a":1,"b":2}`},
		{name: "empty", in: "   ", want: "{}"},
		{name: "truncated json", in: `{"height": 460, "html": "<img src=data:image/jpeg;base64,abc`, want: "{}"},
		{name: "non-object json array", in: `[1, 2, 3]`, want: "{}"},
		{name: "non-object json scalar", in: `"hello"`, want: "{}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := WireToolArguments(tc.in); got != tc.want {
				t.Fatalf("WireToolArguments(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
