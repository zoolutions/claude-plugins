package load

import (
	"math"
	"regexp"
	"testing"
)

// The tests of test/load_test.rb, one Go test per Ruby test, named alike.

func fp(v float64) *float64 { return &v }
func ip(v int) *int         { return &v }

// reading is the Ruby suite's check helper: cpu 56.5, mem 45, load 39.5 on
// 12 cores and a healthy disk, changed by edit.
func reading(edit func(r *Reading)) Reading {
	r := Reading{CPU: fp(56.5), Mem: fp(45), Load: fp(39.5), Cores: ip(12), Disk: &Disk{61, 300}}
	if edit != nil {
		edit(&r)
	}
	return r
}

func thresholds(edit func(t *Thresholds)) Thresholds {
	t := Defaults
	if edit != nil {
		edit(&t)
	}
	return t
}

func check(t *testing.T, r Reading, th ...Thresholds) (string, int) {
	t.Helper()
	limits := Defaults
	if len(th) > 0 {
		limits = th[0]
	}
	line, code, err := Check(r, limits)
	if err != nil {
		t.Fatalf("Check raised %v", err)
	}
	return line, code
}

func wantCheck(t *testing.T, r Reading, line string, code int) {
	t.Helper()
	if gotLine, gotCode := check(t, r); gotLine != line || gotCode != code {
		t.Errorf("got (%q, %d), want (%q, %d)", gotLine, gotCode, line, code)
	}
}

func wantCode(t *testing.T, r Reading, th Thresholds, code int) {
	t.Helper()
	if _, got := check(t, r, th); got != code {
		t.Errorf("exit %d, want %d", got, code)
	}
}

func wantMatch(t *testing.T, s, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(s) {
		t.Errorf("%q does not match /%s/", s, pattern)
	}
}

// --- check: the issue's example lines, exactly -----------------------------

func TestTheAcceptanceLine(t *testing.T) {
	wantCheck(t, Reading{CPU: fp(56.5), Mem: fp(45), Pressure: ip(1), Load: fp(39.5), Cores: ip(12), Disk: &Disk{61, 300}},
		"cpu 57% · mem 45% free · disk 61% free · load 39.5/12 — ok", 0)
}

func TestAWarnLevelIsReportedNotGated(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Pressure, r.Load = fp(45), fp(44), ip(2), fp(33.1) }),
		"cpu 45% · mem 44% free (warn) · disk 61% free · load 33.1/12 — ok", 0)
}

func TestASaturatedCPUIsBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Load = fp(93), fp(14.2) }),
		"cpu 93% · mem 45% free · disk 61% free · load 14.2/12 — busy (cpu over 85%)", 3)
}

func TestShortMemoryIsBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Load = fp(41), fp(12), fp(6.0) }),
		"cpu 41% · mem 12% free · disk 61% free · load 6.0/12 — busy (memory under 20% free)", 3)
}

func TestCriticalPressureIsBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Pressure, r.Load = fp(41), fp(31), ip(4), fp(6.0) }),
		"cpu 41% · mem 31% free (critical) · disk 61% free · load 6.0/12 — busy (memory pressure critical)", 3)
}

func TestPSIOverTheLimitIsBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.PSI, r.Load = fp(41), fp(38), fp(14.2), fp(6.0) }),
		"cpu 41% · mem 38% free (psi 14.2) · disk 61% free · load 6.0/12 — busy (memory pressure 14.2 over 10)", 3)
}

func TestBothReasons(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Load = fp(93), fp(12), fp(30.1) }),
		"cpu 93% · mem 12% free · disk 61% free · load 30.1/12 — busy (cpu over 85%, memory under 20% free)", 3)
}

func TestUnknownCPULetsMemoryDecide(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU = nil }), "cpu unknown · mem 45% free · disk 61% free · load 39.5/12 — ok", 0)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem = nil, fp(12) }), Defaults, 3)
}

func TestUnknownMemoryLetsCPUDecide(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem = fp(93), nil }),
		"cpu 93% · mem unknown · disk 61% free · load 39.5/12 — busy (cpu over 85%)", 3)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem = fp(41), nil }), Defaults, 0)
}

func TestBothUnknownIsUnknownWhateverTheLoad(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Disk, r.Load = nil, nil, nil, fp(3.2) }),
		"cpu unknown · mem unknown · disk unknown · load 3.2/12 — unknown", 0)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Load = nil, nil, fp(400) }), Defaults, 0)
}

// --- check: boundaries, rounding and the load average ----------------------

func TestExactlyAtAThresholdIsOkAndJustPastItIsBusy(t *testing.T) {
	for _, tc := range []struct {
		edit func(r *Reading)
		code int
	}{
		{func(r *Reading) { r.CPU = fp(85.0) }, 0}, {func(r *Reading) { r.CPU = fp(85.01) }, 3},
		{func(r *Reading) { r.Mem = fp(20.0) }, 0}, {func(r *Reading) { r.Mem = fp(19.99) }, 3},
		{func(r *Reading) { r.PSI = fp(10.0) }, 0}, {func(r *Reading) { r.PSI = fp(10.01) }, 3},
	} {
		wantCode(t, reading(tc.edit), Defaults, tc.code)
	}
}

func TestThresholdsCompareTheUnroundedValue(t *testing.T) {
	line, code := check(t, reading(func(r *Reading) { r.CPU = fp(85.4) }))
	if code != 3 {
		t.Errorf("exit %d", code)
	}
	wantMatch(t, line, `\Acpu 85% `)
}

func TestCustomThresholds(t *testing.T) {
	wantCode(t, reading(func(r *Reading) { r.CPU = fp(93) }), thresholds(func(t *Thresholds) { t.MaxCPU = 95 }), 0)
	wantCode(t, reading(func(r *Reading) { r.CPU = fp(60) }), thresholds(func(t *Thresholds) { t.MaxCPU = 50 }), 3)
	wantCode(t, reading(func(r *Reading) { r.Mem = fp(30) }), thresholds(func(t *Thresholds) { t.MinMem = 35 }), 3)
	wantCode(t, reading(func(r *Reading) { r.Mem = fp(12) }), thresholds(func(t *Thresholds) { t.MinMem = 10 }), 0)
}

func TestAFractionalThresholdPrintsAsGiven(t *testing.T) {
	line, _ := check(t, reading(func(r *Reading) { r.CPU = fp(80) }), thresholds(func(t *Thresholds) { t.MaxCPU = 72.5 }))
	wantMatch(t, line, `busy \(cpu over 72\.5%\)\z`)
	line, _ = check(t, reading(func(r *Reading) { r.Mem = fp(30) }), thresholds(func(t *Thresholds) { t.MinMem = 30.5 }))
	wantMatch(t, line, `busy \(memory under 30\.5% free\)\z`)
}

func TestTheLoadAverageNeverChangesTheExit(t *testing.T) {
	wantCode(t, reading(func(r *Reading) { r.Load = fp(0.1) }), Defaults, 0)
	wantCode(t, reading(func(r *Reading) { r.Load = fp(1000) }), Defaults, 0)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Load = fp(99), fp(0.1) }), Defaults, 3)
}

func TestAnUnknownLoadOrCoreCountPrintsUnknown(t *testing.T) {
	line, _ := check(t, reading(func(r *Reading) { r.Load = nil }))
	wantMatch(t, line, ` · disk 61% free · load unknown — ok\z`)
	line, _ = check(t, reading(func(r *Reading) { r.Cores = nil }))
	wantMatch(t, line, ` · disk 61% free · load 39\.5/\? — ok\z`)
}

func TestMemoryFreeUnknownWithCriticalPressureIsStillBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Pressure, r.Load = fp(41), nil, ip(4), fp(6.0) }),
		"cpu 41% · mem unknown (critical) · disk 61% free · load 6.0/12 — busy (memory pressure critical)", 3)
}

// A pressure reading alone is no memory figure: below critical it gates
// nothing, so with no CPU either the verdict stays unknown.
func TestALonePressureReadingBelowCriticalIsUnknown(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Disk, r.Pressure, r.Load = nil, nil, nil, ip(2), fp(3.2) }),
		"cpu unknown · mem unknown (warn) · disk unknown · load 3.2/12 — unknown", 0)
	wantCheck(t, reading(func(r *Reading) {
		r.CPU, r.Mem, r.Disk, r.Pressure, r.PSI, r.Load = nil, nil, nil, ip(1), fp(0), fp(3.2)
	}),
		"cpu unknown · mem unknown · disk unknown · load 3.2/12 — unknown", 0)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem, r.PSI = nil, nil, fp(12) }), Defaults, 3)
}

func TestAZeroPSIIsNotPrinted(t *testing.T) {
	if line, _ := check(t, reading(func(r *Reading) { r.PSI = fp(0) })); line != "cpu 57% · mem 45% free · disk 61% free · load 39.5/12 — ok" {
		t.Errorf("got %q", line)
	}
}

// --- disk: the two floors, the line -----------------------------------------

func TestADiskUnderThePercentFloorIsBusyAndPrintsTheGigabytes(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.Disk = &Disk{4.0, 180.2} }),
		"cpu 57% · mem 45% free · disk 4% free (180 GB) · load 39.5/12 — busy (disk under 10% free)", 3)
}

func TestADiskUnderTheGigabyteFloorIsBusy(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.Disk = &Disk{30.0, 18.4} }),
		"cpu 57% · mem 45% free · disk 30% free (18 GB) · load 39.5/12 — busy (disk under 20 GB free)", 3)
}

func TestBothDiskFloorsGiveBothReasons(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.Disk = &Disk{4.0, 18.9} }),
		"cpu 57% · mem 45% free · disk 4% free (18 GB) · load 39.5/12 — busy (disk under 10% free, disk under 20 GB free)", 3)
}

func TestTheGigabytesRoundDownSoTheyNeverReadAsTheFloor(t *testing.T) {
	line, _ := check(t, reading(func(r *Reading) { r.Disk = &Disk{30.0, 19.99} }))
	wantMatch(t, line, `disk 30% free \(19 GB\)`)
}

func TestThePercentRoundsDownWhenItGatesSoItNeverReadsAsTheFloor(t *testing.T) {
	line, _ := check(t, reading(func(r *Reading) { r.Disk = &Disk{9.6, 100.0} }))
	wantMatch(t, line, `disk 9% free \(100 GB\)`)
	wantMatch(t, line, `disk under 10% free`)
}

func TestExactlyAtADiskFloorIsOkAndJustUnderItIsBusy(t *testing.T) {
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{10.0, 20.0} }), Defaults, 0)
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{9.99, 500.0} }), Defaults, 3)
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{50.0, 19.99} }), Defaults, 3)
}

func TestCustomDiskFloors(t *testing.T) {
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{5, 100} }), thresholds(func(t *Thresholds) { t.MinDisk = 4 }), 0)
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{5, 100} }), thresholds(func(t *Thresholds) { t.MinDisk = 6 }), 3)
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{50, 8} }), thresholds(func(t *Thresholds) { t.MinDiskGB = 5 }), 0)
	gb := thresholds(func(t *Thresholds) { t.MinDiskGB = 9.5 })
	wantCode(t, reading(func(r *Reading) { r.Disk = &Disk{50, 8} }), gb, 3)
	line, _ := check(t, reading(func(r *Reading) { r.Disk = &Disk{50, 8} }), gb)
	wantMatch(t, line, `busy \(disk under 9\.5 GB free\)\z`)
}

func TestAnUnknownDiskNeverGates(t *testing.T) {
	wantCheck(t, reading(func(r *Reading) { r.Disk = nil }), "cpu 57% · mem 45% free · disk unknown · load 39.5/12 — ok", 0)
	wantCode(t, reading(func(r *Reading) { r.Disk, r.CPU = nil, fp(99) }), Defaults, 3)
}

func TestAReadableDiskAloneIsOk(t *testing.T) {
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem = nil, nil }), Defaults, 0)
	wantCode(t, reading(func(r *Reading) { r.CPU, r.Mem, r.Disk = nil, nil, &Disk{2, 5} }), Defaults, 3)
}

// --- beyond the Ruby suite ----------------------------------------------------

// Float#round and #floor raise FloatDomainError on NaN and infinity; the
// script does not rescue it, so main exits 1.
func TestANonFiniteFigureRaises(t *testing.T) {
	for _, r := range []Reading{
		reading(func(r *Reading) { r.CPU = fp(math.NaN()) }),
		reading(func(r *Reading) { r.Mem = fp(math.Inf(1)) }),
		reading(func(r *Reading) { r.Disk = &Disk{math.NaN(), 300} }),
		reading(func(r *Reading) { r.Disk = &Disk{5, math.Inf(1)} }),
	} {
		if _, _, err := Check(r, Defaults); err == nil {
			t.Errorf("%+v did not raise", r)
		}
	}
	// An infinite PSI prints as Ruby's format prints it.
	line, _ := check(t, reading(func(r *Reading) { r.PSI = fp(math.Inf(1)) }))
	wantMatch(t, line, `mem 45% free \(psi Inf\).* busy \(memory pressure Inf over 10\)\z`)
	// Halves round away from zero; a huge figure prints every digit.
	line, _ = check(t, reading(func(r *Reading) { r.CPU, r.Mem = fp(-0.5), fp(2.5) }))
	wantMatch(t, line, `\Acpu -1% · mem 3% free`)
	line, _ = check(t, reading(func(r *Reading) { r.Disk = &Disk{1, 1e20} }))
	wantMatch(t, line, `disk 1% free \(100000000000000000000 GB\)`)
}

func TestNumber(t *testing.T) {
	for in, want := range map[float64]string{85: "85", 72.5: "72.5", 14.2: "14.2", 0: "0", 100: "100", 10.05: "10.05",
		0.001: "0", 9.999: "10", 1.10: "1.1", math.Inf(1): "Inf", 1e21: "1000000000000000000000"} {
		if got := Number(in); got != want {
			t.Errorf("Number(%v) = %q, want %q", in, got, want)
		}
	}
	if got := Number(math.Copysign(0, -1)); got != "-0" {
		t.Errorf("Number(-0.0) = %q, want -0", got)
	}
}
