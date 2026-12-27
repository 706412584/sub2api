package repository

import (
	"math"
	"unicode/utf8"
)

const checkinLedgerReferenceIDMaxLen = 512

func truncateCheckinLedgerReferenceID(value string) string {
	if len(value) <= checkinLedgerReferenceIDMaxLen {
		return value
	}
	cut := checkinLedgerReferenceIDMaxLen
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

func validNonNegativeFiniteAmount(amount float64) bool {
	return !math.IsNaN(amount) && !math.IsInf(amount, 0) && amount >= 0
}
