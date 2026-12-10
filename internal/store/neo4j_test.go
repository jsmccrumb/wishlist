package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jsmccrumb/wishlist/internal/store"
)

// @spec STORE-004
func TestNeo4jUnreachableFailsFast(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := store.NewNeo4jStore(ctx, "bolt://127.0.0.1:19999", "neo4j", "badpass")
	if err == nil {
		t.Fatalf("expected error connecting to unreachable Neo4j instance")
	}
}
