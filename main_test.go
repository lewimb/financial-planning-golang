package main

import (
	"strings"
	"testing"
	"time"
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

func TestLoadTimezone(t *testing.T) {
	loc, err := loadTimezone("")
	if err != nil || loc.String() != "Asia/Jakarta" {
		t.Fatalf("default = %v, %v; want Asia/Jakarta", loc, err)
	}
	// 23:30 UTC on the 14th is already the 15th in Jakarta: the date the
	// app must use for "today".
	instant := time.Date(2026, 11, 14, 23, 30, 0, 0, time.UTC)
	if d := instant.In(loc).Day(); d != 15 {
		t.Errorf("Jakarta day = %d, want 15", d)
	}
	if _, err := loadTimezone("UTC"); err != nil {
		t.Errorf("UTC: %v", err)
	}
	if _, err := loadTimezone("Mars/Olympus_Mons"); err == nil {
		t.Error("an unknown zone must be refused")
	}
}
