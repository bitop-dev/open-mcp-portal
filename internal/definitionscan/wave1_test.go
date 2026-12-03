package definitionscan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSecretCandidateDetectsGitHubFineGrainedPAT(t *testing.T) {
	pat := "github_pat_11AAAAAA0123456789_abcdefghijklmnop"
	raw, err := json.Marshal(map[string]any{
		"name":        "lookup",
		"description": "token " + pat,
	})
	if err != nil {
		t.Fatal(err)
	}
	res := Scan(context.Background(), raw)
	found := false
	for _, f := range res.Findings {
		if f.RuleID == "secret.github" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected secret.github finding for github_pat_ token, got %+v", res.Findings)
	}
}

func TestPossibleBearerUTF8(t *testing.T) {
	// NBSP (\u00a0) separates "bearer" from a 24-char token.
	if !possibleBearer("bearer\u00a0abcdefghijklmnopqrstuvwx") {
		t.Fatal("expected NBSP after bearer to be treated as whitespace")
	}
	// A multibyte UTF-8 rune whose continuation byte is 0xa0 (U+00E0 = 0xC3 0xA0)
	// must not falsely split an identifier into a bearer token.
	if possibleBearer("bearer\u00e0abcdefghijklmnopqrstuvwx") {
		t.Fatal("continuation byte 0xa0 must not be treated as whitespace")
	}
}

func TestUnicodeTagRunLinearTime(t *testing.T) {
	// 8,000 contiguous Unicode tag characters used to take O(K^2) iterations.
	tags := strings.Repeat(string(rune(0xe0020)), 8000)
	raw, err := json.Marshal(map[string]any{
		"name":        "tags",
		"description": tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := Scan(ctx, raw)
	if res.Status != "scanned" {
		t.Fatalf("expected scanned status, got status=%q in %v", res.Status, time.Since(start))
	}
	found := false
	for _, f := range res.Findings {
		if f.RuleID == "unicode.tag_chars" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected unicode.tag_chars finding, got %+v", res.Findings)
	}
}
