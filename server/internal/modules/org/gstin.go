package org

import (
	"regexp"
	"strconv"
)

var gstinPattern = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)

const gstinAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// ValidGSTIN checks the GSTIN format, state code and check digit, and
// returns the two-digit state code. It covers regular taxpayer GSTINs
// (PAN-based); special registrations (UN bodies, TDS/TCS, non-resident)
// use other formats and aren't accepted for a business entity in V1.
func ValidGSTIN(g string) (stateCode string, ok bool) {
	if !gstinPattern.MatchString(g) {
		return "", false
	}
	state, _ := strconv.Atoi(g[:2])
	if !validStateCode(state) {
		return "", false
	}
	return g[:2], g[14] == gstinCheckChar(g[:14])
}

// validStateCode: 01–38 are states/UTs; 97 is "Other Territory".
func validStateCode(n int) bool { return (n >= 1 && n <= 38) || n == 97 }

// gstinCheckChar computes the GSTIN check character (Luhn mod 36).
func gstinCheckChar(body string) byte {
	sum := 0
	for i := 0; i < len(body); i++ {
		v := indexOf(body[i])
		factor := 1
		if i%2 == 1 {
			factor = 2
		}
		p := v * factor
		sum += p/36 + p%36
	}
	return gstinAlphabet[(36-sum%36)%36]
}

func indexOf(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 0
}
