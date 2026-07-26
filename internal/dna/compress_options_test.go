package dna

import (
	"strings"
	"testing"
)

func TestCompressWithOptions_PreservesTechnicalWhitelist(t *testing.T) {
	result := CompressWithOptions("The MCP should use the API.", Aggressive, CompressionOptions{Language: "en", TechnicalTerms: []string{"The", "MCP", "API"}})
	if !strings.Contains(result.Text, "The MCP") || !strings.Contains(result.Text, "API") {
		t.Fatalf("technical terms must survive compression: %q", result.Text)
	}
}

func TestCompressWithOptions_SpanishLexicon(t *testing.T) {
	result := CompressWithOptions("Por favor, quizás el servicio debe registrar eventos.", Aggressive, CompressionOptions{Language: "es"})
	if strings.Contains(strings.ToLower(result.Text), "por favor") || strings.Contains(strings.ToLower(result.Text), "quizás") || strings.Contains(strings.ToLower(result.Text), " el ") {
		t.Fatalf("Spanish lexical terms should be filtered: %q", result.Text)
	}
	if !strings.Contains(result.Text, "servicio") {
		t.Fatalf("architecture content must remain: %q", result.Text)
	}
}
