//go:build integration

package spike

import "testing"

func TestSpike_AC13_DeliberateFailure(t *testing.T) {
	t.Fatal("deliberate failure: AC-13 integration spike")
}
