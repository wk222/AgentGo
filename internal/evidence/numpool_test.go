package evidence

import (
	"strings"
	"testing"
	"time"
)

func TestExemptsDatesTimesAndSmallInts(t *testing.T) {
	p := NewNumPool()
	// Nothing harvested — so anything substantive must fail…
	if err := p.Check("增长率 25.5%"); err == nil {
		t.Fatal("a substantive number with no provenance must be refused")
	}
	// …but the文字 parts of life are not business numbers.
	if err := p.Check("2024年3月5日 15:04 开会，第 3 项，共 5 人，1. 甲 2. 乙"); err != nil {
		t.Fatalf("dates, times, ordinals and small ints are exempt: %v", err)
	}
	// 11 exceeds the small-int ceiling: needs provenance.
	if err := p.Check("完成 11 项"); err == nil {
		t.Fatal("11 must need provenance")
	}
}

func TestHarvestedNumberPassesByteExactAndRounded(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"rows":[{"growth":92.317,"total":5200}]}`)
	if err := p.Check("增长 92.3，总量 5200"); err != nil {
		t.Fatalf("rounding to the written decimals must pass: %v", err)
	}
	if err := p.Check("增长 92.4"); err == nil {
		t.Fatal("a wrong rounding must fail")
	}
}

func TestPercentMayComeFromDecimalForm(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"ratio":0.923}`)
	if err := p.Check("占比 92.3%"); err != nil {
		t.Fatalf("0.923 must back 92.3%%: %v", err)
	}
}

func TestStaleDataCannotBePublished(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"stale":true,"growth":25.5}`)
	err := p.Check("增长 25.5%")
	if err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("stale-only provenance must be refused as expired, got %v", err)
	}
}

func TestTTLExpiresEvidence(t *testing.T) {
	p := NewNumPool()
	p.now = func() time.Time { return time.Unix(1000, 0) }
	p.Add(`{"growth":25.5}`)
	p.now = func() time.Time { return time.Unix(1000, 0).Add(NumPoolTTL + time.Minute) }
	if err := p.Check("增长 25.5"); err == nil {
		t.Fatal("evidence older than the TTL must no longer vouch")
	}
}

func TestCommaGroupedNumbers(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"total":1234567}`)
	if err := p.Check("总量 1,234,567"); err != nil {
		t.Fatalf("comma grouping must parse: %v", err)
	}
}

func TestIdentifierDigitsAreNotQuantities(t *testing.T) {
	p := NewNumPool()
	// SHA-256, gate-0001, v2, COVID-19: digits inside letter-mixed tokens are
	// parts of names, not measurements — no provenance needed.
	if err := p.Check("SHA-256 parity verified on gate-0001, v2 rollout, COVID-19 cohort"); err != nil {
		t.Fatalf("identifier digits must be exempt: %v", err)
	}
	// A bare quantity in the same message still needs provenance.
	if err := p.Check("SHA-256 verified, growth 42.5"); err == nil {
		t.Fatal("bare quantities are still checked even next to identifiers")
	}
}

func TestDegradedRequiresAsOfOnEveryStaleNumber(t *testing.T) {
	p := NewNumPool()
	// Stale evidence WITHOUT as_of: the cutoff is unknowable, so degraded
	// publishing must be refused even though the number itself has provenance.
	p.Add(`{"stale":true,"growth":25.5}`)
	if _, err := p.CheckAllowStale("增长 25.5%"); err == nil {
		t.Fatal("stale numbers without as_of must refuse degraded publishing")
	}
	// With as_of: passes and reports the cutoff.
	p2 := NewNumPool()
	p2.Add(`{"stale":true,"as_of":"15:04","growth":25.5}`)
	asOfs, err := p2.CheckAllowStale("增长 25.5%")
	if err != nil || len(asOfs) != 1 || asOfs[0] != "15:04" {
		t.Fatalf("want as_of [15:04], got %v %v", asOfs, err)
	}
	// Fresh evidence: not a degraded send at all.
	p3 := NewNumPool()
	p3.Add(`{"growth":25.5}`)
	asOfs, err = p3.CheckAllowStale("增长 25.5%")
	if err != nil || len(asOfs) != 0 {
		t.Fatalf("fresh evidence is a normal send: %v %v", asOfs, err)
	}
}

func TestChineseScaleUnitsWanAndYi(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"total":1300000,"revenue":200000000}`)
	if err := p.Check("总量 130万，营收 2亿"); err != nil {
		t.Fatalf("raw evidence must back 万/亿 writings: %v", err)
	}
	// Precision scales with the unit: 131234 rounds to 13万 and to 13.12万.
	p2 := NewNumPool()
	p2.Add(`{"total":131234}`)
	if err := p2.Check("总量 13万"); err != nil {
		t.Fatalf("131234 must round to 13万: %v", err)
	}
	if err := p2.Check("总量 13.12万"); err != nil {
		t.Fatalf("131234 must round to 13.12万: %v", err)
	}
	if err := p2.Check("总量 13.13万"); err == nil {
		t.Fatal("131234 must not round to 13.13万")
	}
}

func TestEvidenceWrittenInWanBacksRawNumbers(t *testing.T) {
	p := NewNumPool()
	p.Add(`通报：总量 130万 已到位`)
	if err := p.Check("total is 1300000 units"); err != nil {
		t.Fatalf("万-written evidence must back raw digits: %v", err)
	}
}

func TestDerivedPercentageFromRatio(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"done":520,"total":540}`)
	if err := p.Check("完成率 96.3%"); err != nil {
		t.Fatalf("520/540=96.3%% must be accepted as derived: %v", err)
	}
	if err := p.Check("完成率 88.8%"); err == nil {
		t.Fatal("a percentage no pair derives must still be refused")
	}
}

func TestDerivedSumAndDifference(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"east":1200,"west":350}`)
	if err := p.Check("合计 1550"); err != nil {
		t.Fatalf("1200+350 must back the sum: %v", err)
	}
	if err := p.Check("差值 850"); err != nil {
		t.Fatalf("1200-350 must back the difference: %v", err)
	}
	if err := p.Check("合计 1024"); err == nil {
		t.Fatal("a number no pair derives must still be refused")
	}
}

func TestDerivedFromStaleOnlyIsRefusedAsExpired(t *testing.T) {
	p := NewNumPool()
	p.Add(`{"stale":true,"done":520,"total":540,"as_of":"10:00"}`)
	err := p.Check("完成率 96.3%")
	if err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("derived numbers from stale data must be refused as expired, got %v", err)
	}
	// …but the degraded path accepts them and can name the cutoff.
	asOfs, err := p.CheckAllowStale("完成率 96.3%")
	if err != nil {
		t.Fatalf("degraded publish must accept derived numbers with as_of: %v", err)
	}
	if len(asOfs) != 1 || asOfs[0] != "10:00" {
		t.Fatalf("expected as_of 10:00, got %v", asOfs)
	}
}

func TestDerivationIsWithinSingleEvidenceItem(t *testing.T) {
	p := NewNumPool()
	// 520 and 540 live in separate fetches — no cross-item arithmetic.
	p.Add(`{"done":520}`)
	p.Add(`{"total":540}`)
	if err := p.Check("完成率 96.3%"); err == nil {
		t.Fatal("derivation must not reach across separate evidence items")
	}
}
