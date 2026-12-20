package food

import (
	"encoding/json"
	"testing"
)

func TestPresentToolSchemaIsServerOwned(t *testing.T) {
	if !json.Valid(PresentTool.Parameters) {
		t.Fatal("present schema is not valid JSON")
	}
	if len(PresentTool.Parameters) > 3000 {
		t.Fatalf("present schema is %d bytes, keep it compact", len(PresentTool.Parameters))
	}
}
