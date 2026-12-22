package main

import (
	"math"
	"testing"
)

func TestStopWindow(t *testing.T) {
	// 2026-12-22 华天: 12.500 sits only 1.21 ATR away, so it must fall outside the window.
	lo, hi := stopWindow(13.25, 0.621, 400, 609.7337)
	if math.Abs(lo-11.7257) > 1e-3 || math.Abs(hi-12.4427) > 1e-3 {
		t.Fatalf("window = [%.4f, %.4f]", lo, hi)
	}
	if compliant(12.5, lo, hi) || !compliant(12.32, lo, hi) {
		t.Fatal("12.500 must be rejected and 12.320 accepted")
	}
	// 富联 900 股: budget floor is above the ATR ceiling, so nothing is compliant.
	lo, hi = stopWindow(37.42, 2.087, 900, 609.7337)
	if lo <= hi || compliant(35, lo, hi) || compliant(36.8, lo, hi) {
		t.Fatal("oversized position must have an empty window")
	}
}

func TestParseStops(t *testing.T) {
	m, err := parseStops("sh601138:33.76, sz002185:12.32")
	if err != nil || m["sh601138"] != 33.76 || m["sz002185"] != 12.32 {
		t.Fatalf("got %v, %v", m, err)
	}
	for _, bad := range []string{"sh601138", "sh601138:x", "sh601138:-1"} {
		if _, err := parseStops(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestSigmaContributionsSumToTotal(t *testing.T) {
	r := [][]float64{{0.01, -0.02, 0.03}, {0.02, -0.01, 0.01}}
	s, rc := sigma([]float64{100, 50}, r)
	if math.Abs(rc[0]+rc[1]-s) > 1e-9 {
		t.Fatalf("contributions %v do not sum to %.6f", rc, s)
	}
}
