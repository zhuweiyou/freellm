package opencode

import (
	"context"
	"testing"
)

func TestGatewayModelsUsesBuiltinCatalog(t *testing.T) {
	var gateway Gateway
	models := gateway.Models(context.Background())
	if len(models) != len(builtinModels) {
		t.Fatalf("models = %d, want %d", len(models), len(builtinModels))
	}
	for _, item := range models {
		if item.ID == "" || item.OwnedBy != "opencode" || !item.Free {
			t.Errorf("bad model metadata: %+v", item)
		}
	}
}
