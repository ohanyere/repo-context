package cart

import "testing"

func TestEmpty(t *testing.T) {
	if Total(0, 0) != 0 {
		t.Fail()
	}
}
