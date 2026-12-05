package org

import "testing"

func TestValidGSTIN(t *testing.T) {
	// 27AAPFU0939F1ZV is the widely published sample GSTIN; it anchors the
	// check-digit algorithm. The second value is a regression case.
	valid := map[string]string{
		"27AAPFU0939F1ZV": "27",
		"29AAGCB7383J1Z4": "29",
	}
	for g, state := range valid {
		got, ok := ValidGSTIN(g)
		if !ok || got != state {
			t.Errorf("ValidGSTIN(%s) = %q, %v; want %q, true", g, got, ok, state)
		}
	}
	invalid := []string{
		"27AAPFU0939F1ZW", // wrong check digit
		"27aapfu0939f1zv", // lower case
		"99AAPFU0939F1ZV", // unknown state
		"27AAPFU0939F1Z",  // too short
		"",
	}
	for _, g := range invalid {
		if _, ok := ValidGSTIN(g); ok {
			t.Errorf("ValidGSTIN(%q) accepted", g)
		}
	}
	// Every body has exactly one valid check character.
	body := "07AAACR5055K1Z"
	ok := 0
	for i := 0; i < len(gstinAlphabet); i++ {
		if _, valid := ValidGSTIN(body + string(gstinAlphabet[i])); valid {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("want exactly one valid check char, got %d", ok)
	}
}
