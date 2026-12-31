package main

import (
	"encoding/base64"
	"testing"
)

func TestParseStudioConfig(t *testing.T) {
	t.Run("empty returns empty object", func(t *testing.T) {
		got, err := parseStudioConfig("")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(got) != "{}" {
			t.Fatalf("expected {}, got %s", string(got))
		}
	})

	t.Run("valid base64 json object", func(t *testing.T) {
		raw := `{"name":"Terrarium","links":[]}`
		encoded := base64.StdEncoding.EncodeToString([]byte(raw))
		got, err := parseStudioConfig(encoded)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(got) != `{"links":[],"name":"Terrarium"}` {
			t.Fatalf("unexpected normalized json: %s", string(got))
		}
	})

	t.Run("invalid base64 fails", func(t *testing.T) {
		if _, err := parseStudioConfig("!!!not-base64!!!"); err == nil {
			t.Fatalf("expected error for invalid base64")
		}
	})

	t.Run("json array fails", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte(`[1,2,3]`))
		if _, err := parseStudioConfig(encoded); err == nil {
			t.Fatalf("expected error for JSON array")
		}
	})

	t.Run("json null fails", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte(`null`))
		if _, err := parseStudioConfig(encoded); err == nil {
			t.Fatalf("expected error for JSON null")
		}
	})
}
