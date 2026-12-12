package verifiers

import (
	"encoding/json"
	"math"
	"testing"
)

func TestRound30CacheDirectMapRejectsInvalidAddrBitsAndSanitizesNaNMaxScore(t *testing.T) {
	addr := int64(42)
	if _, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits: 0,
		WordSizeBits:    32,
		WordsPerBlock:   4,
		CacheDataWords:  64,
		StudentAddress:  &addr,
		MaxScore:        10,
	}); err == nil {
		t.Fatal("expected MainMemAddrBits=0 to be rejected")
	}

	if _, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits: 65,
		WordSizeBits:    32,
		WordsPerBlock:   4,
		CacheDataWords:  64,
		MaxScore:        10,
	}); err == nil {
		t.Fatal("expected MainMemAddrBits=65 to be rejected")
	}

	for _, badMax := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		rep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
			MainMemAddrBits: 32,
			WordSizeBits:    32,
			WordsPerBlock:   4,
			CacheDataWords:  64,
			MaxScore:        badMax,
		})
		if err != nil {
			t.Fatalf("VerifyCacheDirectMap with bad MaxScore=%v failed: %v", badMax, err)
		}
		if _, err := json.Marshal(rep); err != nil {
			t.Fatalf("expected report with sanitized MaxScore to be JSON-marshalable: %v", err)
		}
		if rep.MaxScore != 0 || rep.SuggestedScore != 0 {
			t.Fatalf("expected sanitized scores=0, got max=%v suggested=%v", rep.MaxScore, rep.SuggestedScore)
		}
	}
}
