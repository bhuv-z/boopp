package notify

import "testing"

func TestStatusValues(t *testing.T) {
	tests := []struct {
		got  Status
		want string
	}{
		{StatusShown, "shown"},
		{StatusUnsupported, "unsupported"},
		{StatusFailed, "failed"},
	}
	for _, tc := range tests {
		if string(tc.got) != tc.want {
			t.Errorf("status = %q, want %q", tc.got, tc.want)
		}
	}
}

func TestResultComparable(t *testing.T) {
	a := Result{Status: StatusFailed, Reason: "empty title"}
	b := Result{Status: StatusFailed, Reason: "empty title"}
	if a != b {
		t.Errorf("equal results compare unequal: %v vs %v", a, b)
	}
}
