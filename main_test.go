package main

import (
	"strings"
	"testing"
)

func TestCheckSecretRefusesShortKeys(t *testing.T) {
	for _, s := range []string{"", "short-key!", strings.Repeat("x", minSecretLen-1)} {
		if err := checkSecret(s); err == nil {
			t.Errorf("%d-char secret accepted", len(s))
		}
	}
	if err := checkSecret(strings.Repeat("x", minSecretLen)); err != nil {
		t.Errorf("%d-char secret refused: %v", minSecretLen, err)
	}
}
