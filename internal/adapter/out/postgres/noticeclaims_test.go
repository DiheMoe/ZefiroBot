package postgres

import (
	"context"
	"testing"
	"time"
)

func TestClaimSucceedsOnlyOnceAndExpiresAtTheGivenTime(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	claims := NewNoticeClaims(pool)
	claim := func(expires time.Time) bool {
		t.Helper()
		ok, err := claims.Claim(ctx, "notice:global:u:2026-12-08", expires)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	first := claim(time.Now().Add(-time.Second))
	afterExpiry := claim(time.Now().Add(time.Hour))
	beforeExpiry := claim(time.Now().Add(time.Hour))

	if !first || !afterExpiry || beforeExpiry {
		t.Fatalf("first %v, after it expired %v, before the second expired %v, want true, true, false", first, afterExpiry, beforeExpiry)
	}
}
