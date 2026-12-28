package version

import "testing"

func TestLess(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{{"0.1.0", "0.2.0", true}, {"0.9.0", "0.10.0", true}, {"1.0.0", "0.9.9", false}, {"0.1.0", "v0.1.0", false}} {
		if got, err := Less(tt.a, tt.b); err != nil || got != tt.want {
			t.Errorf("Less(%s, %s) = %v, %v", tt.a, tt.b, got, err)
		}
	}
	for _, bad := range []string{"", "1.2", "a.b.c", "1.2.-3"} {
		if _, err := Less(bad, Current); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := Less(Current, Current); err != nil {
		t.Error(err)
	}
}
